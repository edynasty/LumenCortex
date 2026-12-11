package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func cr1bStrPtr(s string) *string { return &s }

func seedCR1BSession(t *testing.T, engine *Engine, s session.Session) {
	t.Helper()
	now := time.Now().UTC()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = now
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = now
	}
	if err := engine.store.Create(context.Background(), s); err != nil {
		t.Fatalf("seed session %s: %v", s.ID, err)
	}
}

func seedCR1BRawMessage(t *testing.T, engine *Engine, sessionID string, seq int64, role, rawJSON string) {
	t.Helper()
	engineSQL(t, engine,
		`INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, ?, ?)`,
		sessionID, seq, role, rawJSON,
	)
}

func seedCR1BTaskState(t *testing.T, engine *Engine, sessionID string, state taskstate.State) {
	t.Helper()
	if state.Version == 0 {
		state.Version = 1
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal task state for %s: %v", sessionID, err)
	}
	engineSQL(t, engine,
		`INSERT INTO task_states(session_id, version, created_at, reason, json) VALUES(?, ?, ?, ?, ?)`,
		sessionID, state.Version, time.Now().UTC().Format(time.RFC3339Nano), "cr1b_test_seed", string(raw),
	)
}

// TestCR1BThreeStateOverviewAndHostVsAgentSemantics verifies the CR-1B 3-state contract
// ("summary", "withheld", "unknown"), lifecycle Status preservation, exact Host vs Agent NextHint
// separation, wire-byte deltas, source_missing note visibility asymmetry, transcript/before-only
// non-hinting, and unchanged error paths (missing session, agent maintenance-session refusal).
func TestCR1BThreeStateOverviewAndHostVsAgentSemantics(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	reader := newTestSession(t, engine, "cr1b reader")
	agentReader := threadReader{engine: engine, sessionID: reader.ID, workspace: root}

	// 1. Summary via Final / Brief / OpenUnits / Tasks / non-empty Note / non-withdrawn Child.
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_sum_final", Goal: "Final summary", Status: "completed", Final: cr1bStrPtr("Resolved root cause.")})
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_sum_brief", Goal: "Brief summary", Status: "active"})
	seedCR1BTaskState(t, engine, "cr1b_sum_brief", taskstate.State{Brief: "Active structured brief"})

	seedCR1BSession(t, engine, session.Session{ID: "cr1b_sum_unit", Goal: "Open unit summary", Status: "active"})
	stUnit := taskstate.State{}
	mgr := stUnit.Units()
	if _, err := mgr.Add(taskstate.WorkUnit{ID: "u1", Goal: "Fix parser", Status: taskstate.WorkActive}); err != nil {
		t.Fatal(err)
	}
	stUnit.SetUnits(mgr)
	seedCR1BTaskState(t, engine, "cr1b_sum_unit", stUnit)

	seedCR1BSession(t, engine, session.Session{ID: "cr1b_sum_task", Goal: "Task summary", Status: "paused"})
	seedCR1BTaskState(t, engine, "cr1b_sum_task", taskstate.State{
		Tasks: []taskstate.Task{{ID: "t1", State: "running", Objective: "Investigate timeout"}},
	})

	seedCR1BSession(t, engine, session.Session{ID: "cr1b_sum_parent", Goal: "Parent with child", Status: "completed"})
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_sum_child", Goal: "Visible child", Status: "completed"})
	engineSQL(t, engine,
		`INSERT INTO session_relations(parent_session_id, child_session_id, kind, created_at, metadata_json) VALUES(?, ?, ?, ?, ?)`,
		"cr1b_sum_parent", "cr1b_sum_child", "child", time.Now().UTC().Format(time.RFC3339Nano), "{}",
	)

	summaryCases := []struct {
		id     string
		status string
	}{
		{"cr1b_sum_final", "completed"},
		{"cr1b_sum_brief", "active"},
		{"cr1b_sum_unit", "active"},
		{"cr1b_sum_task", "paused"},
		{"cr1b_sum_parent", "completed"},
	}
	for _, tc := range summaryCases {
		hv, err := engine.ReadThread(ctx, tc.id)
		if err != nil {
			t.Fatalf("host ReadThread(%s): %v", tc.id, err)
		}
		if hv.Status != tc.status || hv.OverviewStatus != OverviewSummary || hv.NextHint != "" {
			t.Fatalf("host %s: status=%q overview=%q hint=%q", tc.id, hv.Status, hv.OverviewStatus, hv.NextHint)
		}
		raw, err := agentReader.ReadThread(ctx, tc.id, false, -1)
		if err != nil {
			t.Fatalf("agent ReadThread(%s): %v", tc.id, err)
		}
		av := raw.(ThreadView)
		if av.Status != tc.status || av.OverviewStatus != OverviewSummary || av.NextHint != "" {
			t.Fatalf("agent %s: status=%q overview=%q hint=%q", tc.id, av.Status, av.OverviewStatus, av.NextHint)
		}
		// Exact wire delta vs plain readThread: +27 bytes (`,"overviewStatus":"summary"`).
		legacy, err := engine.readThread(ctx, tc.id, root, false, transcriptRequest{})
		if err != nil {
			t.Fatal(err)
		}
		legacyRaw, _ := json.Marshal(legacy)
		explicitRaw, _ := json.Marshal(hv)
		if len(explicitRaw)-len(legacyRaw) != len(`,"overviewStatus":"summary"`) {
			t.Fatalf("%s wire delta = %d, want 27", tc.id, len(explicitRaw)-len(legacyRaw))
		}
	}

	// 2. Non-qualifying overview fields (Goal + default Resolution + withdrawn-only child) -> "unknown".
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_unknown_plain", Goal: "Goal alone is not summary", Status: "failed"})
	seedCR1BTaskState(t, engine, "cr1b_unknown_plain", taskstate.State{Resolution: taskstate.Resolution{State: "open"}})
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_withdrawn_child", Goal: "Fenced child", Status: "completed"})
	engineSQL(t, engine,
		`INSERT INTO session_relations(parent_session_id, child_session_id, kind, created_at, metadata_json) VALUES(?, ?, ?, ?, ?)`,
		"cr1b_unknown_plain", "cr1b_withdrawn_child", "child", time.Now().UTC().Format(time.RFC3339Nano), "{}",
	)
	if _, err := engine.RevokeSource(ctx, SourceSession, "cr1b_withdrawn_child", "fence_child"); err != nil {
		t.Fatal(err)
	}

	// Host API: OverviewStatus="unknown", NextHint="" (no prompt instruction mixed into Host API).
	hvUnk, err := engine.ReadThread(ctx, "cr1b_unknown_plain")
	if err != nil {
		t.Fatal(err)
	}
	if hvUnk.Status != "failed" || hvUnk.OverviewStatus != OverviewUnknown || hvUnk.NextHint != "" {
		t.Fatalf("host unknown: status=%q overview=%q hint=%q", hvUnk.Status, hvUnk.OverviewStatus, hvUnk.NextHint)
	}
	// Agent overview: OverviewStatus="unknown", fixed non-interpolated NextHint (exact 52 ASCII bytes).
	rawAvUnk, err := agentReader.ReadThread(ctx, "cr1b_unknown_plain", false, -1)
	if err != nil {
		t.Fatal(err)
	}
	avUnk := rawAvUnk.(ThreadView)
	if avUnk.Status != "failed" || avUnk.OverviewStatus != OverviewUnknown || avUnk.NextHint != unknownOverviewNextHint {
		t.Fatalf("agent unknown: status=%q overview=%q hint=%q", avUnk.Status, avUnk.OverviewStatus, avUnk.NextHint)
	}
	if strings.Contains(avUnk.NextHint, "cr1b_unknown_plain") {
		t.Fatalf("agent nextHint must not interpolate session ID: %q", avUnk.NextHint)
	}
	// Exact wire delta vs plain readThread for host unknown (+27 B) and agent unknown overview (+93 B).
	legacyHostUnk, err := engine.readThread(ctx, "cr1b_unknown_plain", root, false, transcriptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	legacyHostUnkRaw, _ := json.Marshal(legacyHostUnk)
	hostUnkRaw, _ := json.Marshal(hvUnk)
	if len(hostUnkRaw)-len(legacyHostUnkRaw) != len(`,"overviewStatus":"unknown"`) {
		t.Fatalf("host unknown wire delta = %d, want 27", len(hostUnkRaw)-len(legacyHostUnkRaw))
	}
	legacyUnk, err := engine.readThread(ctx, "cr1b_unknown_plain", root, true, transcriptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	legacyUnkRaw, _ := json.Marshal(legacyUnk)
	agentUnkRaw, _ := json.Marshal(avUnk)
	if len(agentUnkRaw)-len(legacyUnkRaw) != 93 {
		t.Fatalf("agent unknown wire delta = %d, want 93", len(agentUnkRaw)-len(legacyUnkRaw))
	}

	// Agent transcript=true and before=0 on unknown: OverviewStatus="unknown", NextHint=""!
	for _, tc := range []struct {
		name       string
		transcript bool
		before     int64
	}{
		{"transcript_true", true, -1},
		{"before_zero", true, 0},
	} {
		rawPg, err := agentReader.ReadThread(ctx, "cr1b_unknown_plain", tc.transcript, tc.before)
		if err != nil {
			t.Fatalf("agent %s: %v", tc.name, err)
		}
		pg := rawPg.(ThreadView)
		if pg.OverviewStatus != OverviewUnknown || pg.NextHint != "" || pg.Transcript == nil {
			t.Fatalf("agent %s: overview=%q hint=%q transcript=%+v", tc.name, pg.OverviewStatus, pg.NextHint, pg.Transcript)
		}
		legacyPg, err := engine.readThread(ctx, "cr1b_unknown_plain", root, true, transcriptRequest{want: tc.transcript, before: tc.before})
		if err != nil {
			t.Fatal(err)
		}
		legacyPgRaw, _ := json.Marshal(legacyPg)
		pgRaw, _ := json.Marshal(pg)
		if len(pgRaw)-len(legacyPgRaw) != len(`,"overviewStatus":"unknown"`) {
			t.Fatalf("agent %s wire delta = %d, want 27", tc.name, len(pgRaw)-len(legacyPgRaw))
		}
	}

	// 2b. Whitespace-only Brief/Final also stay "unknown" (never promoted to "summary").
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_unknown_ws", Goal: "Whitespace only", Status: "completed", Final: cr1bStrPtr("   \t\n  ")})
	seedCR1BTaskState(t, engine, "cr1b_unknown_ws", taskstate.State{Brief: " \r\n\t "})
	if hvWS, err := engine.ReadThread(ctx, "cr1b_unknown_ws"); err != nil || hvWS.OverviewStatus != OverviewUnknown || hvWS.NextHint != "" {
		t.Fatalf("host whitespace-only brief/final: view=%+v err=%v", hvWS, err)
	}
	if rawWS, err := agentReader.ReadThread(ctx, "cr1b_unknown_ws", false, -1); err != nil || rawWS.(ThreadView).OverviewStatus != OverviewUnknown || rawWS.(ThreadView).NextHint != unknownOverviewNextHint {
		t.Fatalf("agent whitespace-only brief/final: raw=%+v err=%v", rawWS, err)
	}

	// 3. source_missing note visibility asymmetry: Host sees note text -> "summary"; Agent sees redacted note -> "unknown" + NextHint.
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_src_missing", Goal: "Source missing note", Status: "completed"})
	seedCR1BTaskState(t, engine, "cr1b_src_missing", taskstate.State{
		NoteSeq: 1,
		Notes: []taskstate.Note{{
			ID:    "n1",
			Text:  "Remember ephemeral_note_target.txt convention",
			By:    taskstate.ByAgent,
			Cites: []taskstate.Cite{{Path: "ephemeral_note_target.txt", Blob: "deadbeef"}},
			At:    time.Now().UTC(),
		}},
	})
	hvMiss, err := engine.ReadThread(ctx, "cr1b_src_missing")
	if err != nil {
		t.Fatal(err)
	}
	if hvMiss.OverviewStatus != OverviewSummary || hvMiss.NextHint != "" ||
		len(hvMiss.Notes) != 1 || hvMiss.Notes[0].Applicability != "source_missing" || hvMiss.Notes[0].Text == "" {
		t.Fatalf("host source_missing note: overview=%q hint=%q notes=%+v, want summary with visible source_missing text", hvMiss.OverviewStatus, hvMiss.NextHint, hvMiss.Notes)
	}
	rawAvMiss, err := agentReader.ReadThread(ctx, "cr1b_src_missing", false, -1)
	if err != nil {
		t.Fatal(err)
	}
	avMiss := rawAvMiss.(ThreadView)
	if avMiss.OverviewStatus != OverviewUnknown || avMiss.NextHint != unknownOverviewNextHint ||
		len(avMiss.Notes) != 1 || avMiss.Notes[0].Applicability != "source_missing" || avMiss.Notes[0].Text != "" {
		t.Fatalf("agent source_missing note: overview=%q hint=%q notes=%+v, want unknown+hint with redacted text", avMiss.OverviewStatus, avMiss.NextHint, avMiss.Notes)
	}

	// 4. Already-withheld session -> "withheld", preserves lifecycle Status, no content/hint, +28 bytes.
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_fenced", Goal: "Secret goal", Status: "paused", Final: cr1bStrPtr("Secret final")})
	if _, err := engine.RevokeSource(ctx, SourceSession, "cr1b_fenced", "withhold_test"); err != nil {
		t.Fatal(err)
	}
	hvWth, err := engine.ReadThread(ctx, "cr1b_fenced")
	if err != nil {
		t.Fatal(err)
	}
	if !hvWth.Withdrawn || hvWth.Status != "paused" || hvWth.OverviewStatus != OverviewWithheld || hvWth.NextHint != "" || hvWth.Goal != "" || hvWth.Final != "" {
		t.Fatalf("host withheld: %+v", hvWth)
	}
	legacyWth, err := engine.readThread(ctx, "cr1b_fenced", root, false, transcriptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	legacyWthRaw, _ := json.Marshal(legacyWth)
	hvWthRaw, _ := json.Marshal(hvWth)
	if len(hvWthRaw)-len(legacyWthRaw) != len(`,"overviewStatus":"withheld"`) {
		t.Fatalf("withheld wire delta = %d, want 28", len(hvWthRaw)-len(legacyWthRaw))
	}
	rawAvWth, err := agentReader.ReadThread(ctx, "cr1b_fenced", true, -1)
	if err != nil {
		t.Fatal(err)
	}
	avWth := rawAvWth.(ThreadView)
	if !avWth.Withdrawn || avWth.Status != "paused" || avWth.OverviewStatus != OverviewWithheld || avWth.NextHint != "" || avWth.Transcript != nil {
		t.Fatalf("agent withheld: %+v", avWth)
	}

	// 5. Missing session & agent maintenance-session refusal still return errors (never "unknown").
	if _, err := engine.ReadThread(ctx, "does_not_exist"); err == nil {
		t.Fatal("expected error for missing session")
	}
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_maint_sess", Goal: "Maintenance", Status: "completed", Metadata: json.RawMessage(`{"purpose":"maintenance"}`)})
	if _, err := agentReader.ReadThread(ctx, "cr1b_maint_sess", false, -1); err == nil {
		t.Fatal("expected error when agent reads maintenance session")
	}
}

// TestCR1BNonInterferenceByNonAccessAdversarialMessages proves the formal invariant
// classify(V, F, M1) == classify(V, F, M2) across all CR1-03 adversarial message payloads:
// empty, visible, cut-only whitespace, 256 KiB NUL folded Content, two 256 KiB U+000B folded rows,
// canonical and case-folded duplicate JSON keys, nested hidden reasoning/echo inside tool_calls
// (1 B vs 256 KiB), top-level 1 MiB hidden reasoning/echo, malformed JSON, and 1,200-level nesting.
func TestCR1BNonInterferenceByNonAccessAdversarialMessages(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	reader := newTestSession(t, engine, "adversarial reader")
	agentReader := threadReader{engine: engine, sessionID: reader.ID, workspace: root}

	fixedTS := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	deepJSON := `{"role":"assistant","content":"visible","extra":` + strings.Repeat("[", 1200) + "0" + strings.Repeat("]", 1200) + `}`
	nul256k, _ := json.Marshal(strings.Repeat("\x00", 256<<10))
	vt256k, _ := json.Marshal(strings.Repeat("\x0b", 256<<10))
	ws4097, _ := json.Marshal(strings.Repeat(" ", 4097))

	cases := []struct {
		name string
		rows []string
	}{
		{"empty_history", nil},
		{"ordinary_visible", []string{`{"role":"user","content":"normal visible text"}`}},
		{"cut_only_4097_spaces", []string{fmt.Sprintf(`{"role":"assistant","content":%s}`, string(ws4097))}},
		{"folded_nul_256k", []string{fmt.Sprintf(`{"role":"assistant","Content":%s}`, string(nul256k))}},
		{"folded_vt_2x256k", []string{
			fmt.Sprintf(`{"role":"assistant","Content":%s}`, string(vt256k)),
			fmt.Sprintf(`{"role":"assistant","Content":%s}`, string(vt256k)),
		}},
		{"dup_canonical_empty_then_visible", []string{`{"role":"assistant","content":"","content":"visible"}`}},
		{"dup_canonical_visible_then_empty", []string{`{"role":"assistant","content":"visible","content":""}`}},
		{"dup_folded_key", []string{`{"role":"assistant","content":"","Content":"visible"}`}},
		{"nested_tool_reasoning_1b", []string{`{"role":"assistant","Content":"","tool_calls":[{"id":"c1","name":"read_file","arguments":"{}","reasoning":"r"}]}`}},
		{"nested_tool_reasoning_256k", []string{
			fmt.Sprintf(`{"role":"assistant","Content":"","tool_calls":[{"id":"c1","name":"read_file","arguments":"{}","reasoning":%q,"echo":%q}]}`,
				strings.Repeat("r", 256<<10), strings.Repeat("e", 256<<10)),
		}},
		{"top_level_hidden_1m", []string{
			fmt.Sprintf(`{"role":"assistant","content":"","reasoning":%q,"echo":{"blob":%q}}`,
				strings.Repeat("R", 1<<20), strings.Repeat("E", 1<<20)),
		}},
		{"malformed_json_and_scalar_root", []string{`{broken json`, `12345`, `"just a string"`}},
		{"deep_nesting_1200", []string{deepJSON}},
	}

	var baselineHostJSON, baselineAgentJSON []byte
	for idx, tc := range cases {
		sid := fmt.Sprintf("cr1b_adv_%02d_%s", idx, tc.name)
		seedCR1BSession(t, engine, session.Session{
			ID:        sid,
			Goal:      "Identical fixed overview V",
			Status:    "completed",
			CreatedAt: fixedTS,
			UpdatedAt: fixedTS,
		})
		for i, raw := range tc.rows {
			seedCR1BRawMessage(t, engine, sid, int64(i+1), "assistant", raw)
		}

		hv, err := engine.ReadThread(ctx, sid)
		if err != nil {
			t.Fatalf("%s host overview failed: %v", tc.name, err)
		}
		if hv.OverviewStatus != OverviewUnknown || hv.NextHint != "" || hv.Status != "completed" {
			t.Fatalf("%s host overview: status=%q overview=%q hint=%q", tc.name, hv.Status, hv.OverviewStatus, hv.NextHint)
		}

		rawAv, err := agentReader.ReadThread(ctx, sid, false, -1)
		if err != nil {
			t.Fatalf("%s agent overview failed: %v", tc.name, err)
		}
		av := rawAv.(ThreadView)
		if av.OverviewStatus != OverviewUnknown || av.NextHint != unknownOverviewNextHint || av.Status != "completed" {
			t.Fatalf("%s agent overview: status=%q overview=%q hint=%q", tc.name, av.Status, av.OverviewStatus, av.NextHint)
		}

		// Normalize ID so we can verify exact byte-for-byte identity of the entire ThreadView JSON across all M_i.
		hv.ID = "NORMALIZED"
		av.ID = "NORMALIZED"
		hb, _ := json.Marshal(hv)
		ab, _ := json.Marshal(av)
		if idx == 0 {
			baselineHostJSON, baselineAgentJSON = hb, ab
		} else {
			if !bytes.Equal(hb, baselineHostJSON) {
				t.Fatalf("%s host ThreadView diverged from empty-history baseline:\ngot:  %s\nwant: %s", tc.name, hb, baselineHostJSON)
			}
			if !bytes.Equal(ab, baselineAgentJSON) {
				t.Fatalf("%s agent ThreadView diverged from empty-history baseline:\ngot:  %s\nwant: %s", tc.name, ab, baselineAgentJSON)
			}
		}

		// Explicit transcript=true on the same adversarial session still works via unchanged Go transcriptPage
		// and emits OverviewStatus="unknown" with NextHint="".
		rawTr, err := agentReader.ReadThread(ctx, sid, true, -1)
		if err != nil {
			t.Fatalf("%s agent transcript=true failed: %v", tc.name, err)
		}
		tv := rawTr.(ThreadView)
		if tv.OverviewStatus != OverviewUnknown || tv.NextHint != "" || tv.Transcript == nil {
			t.Fatalf("%s agent transcript=true: overview=%q hint=%q transcript=%+v", tc.name, tv.OverviewStatus, tv.NextHint, tv.Transcript)
		}
	}

	// Verify cut-only 4,097 spaces still produces a cut marker on transcript=true without fabricating "summary"
	// (CR1-02 regression).
	rawCut, err := agentReader.ReadThread(ctx, "cr1b_adv_02_cut_only_4097_spaces", true, -1)
	if err != nil {
		t.Fatal(err)
	}
	cutView := rawCut.(ThreadView)
	if cutView.OverviewStatus != OverviewUnknown || len(cutView.Transcript.Messages) != 1 || !cutView.Transcript.Messages[0].Cut {
		t.Fatalf("cut-only whitespace transcript view: %+v", cutView)
	}
}

// TestCR1BMaintenanceProjectionWireIdentityAt8KiBCap regresses CR1-01: automatic cognitive
// maintenance uses plain readThread with zero overviewStatus/nextHint keys and zero eviction shift
// at the exact 8,192-byte sourceProjection boundary, while explicit reads emit CR-1B fields.
func TestCR1BMaintenanceProjectionWireIdentityAt8KiBCap(t *testing.T) {
	f := newCognitionFixture(t, true)
	ctx := context.Background()

	sourceID := f.run(t, "Verify port 8080 configuration", cogAnswer("PORT is configured to 8080."))
	for i := 0; i < 2; i++ {
		if _, err := f.engine.store.AppendMessage(ctx, sourceID, "user", protocol.Message{
			Role:    "user",
			Content: strings.Repeat("A", 3200),
		}); err != nil {
			t.Fatal(err)
		}
	}
	srcRef, err := f.engine.store.CognitiveSource(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	baseProj, _, err := f.engine.sourceProjection(ctx, session.MaintenanceSource{Ref: srcRef})
	if err != nil {
		t.Fatal(err)
	}
	if len(baseProj) >= maxSourceProjectionBytes {
		t.Fatalf("initial sourceProjection %d >= %d", len(baseProj), maxSourceProjectionBytes)
	}
	padNeeded := maxSourceProjectionBytes - len(baseProj)
	paddedFinal := "PORT is configured to 8080." + strings.Repeat("Z", padNeeded)
	engineSQL(t, f.engine, `UPDATE sessions SET final = ? WHERE id = ?`, paddedFinal, sourceID)
	updatedRef, err := f.engine.store.CognitiveSource(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	engineSQL(t, f.engine, `UPDATE maintenance_sources SET digest = ? WHERE session_id = ?`, updatedRef.Digest, sourceID)

	exactProj, current, err := f.engine.sourceProjection(ctx, session.MaintenanceSource{Ref: updatedRef})
	if err != nil || !current || len(exactProj) != maxSourceProjectionBytes {
		t.Fatalf("exact boundary sourceProjection: len=%d current=%v err=%v", len(exactProj), current, err)
	}
	projText := string(exactProj)
	if strings.Contains(projText, `"overviewStatus"`) || strings.Contains(projText, `"nextHint"`) {
		t.Fatalf("maintenance projection leaked CR-1B fields")
	}
	if strings.Contains(projText, `"transcriptOmitted"`) || !strings.Contains(projText, `"transcript"`) {
		t.Fatalf("maintenance projection evicted transcript at exact 8,192 B boundary")
	}

	f.maintain(t)
	firstReq := f.maintainer.request(t, 0)
	var batchBody string
	for _, m := range firstReq.Messages {
		if m.Role == "user" && strings.HasPrefix(m.Content, "Maintenance batch.") {
			batchBody = m.Content
			break
		}
	}
	if batchBody == "" {
		t.Fatal("maintainer first request missing maintenance batch")
	}
	if strings.Contains(batchBody, `"overviewStatus"`) || strings.Contains(batchBody, `"nextHint"`) {
		t.Fatal("maintainer first request leaked CR-1B fields")
	}
	if strings.Contains(batchBody, `"transcriptOmitted"`) || !strings.Contains(batchBody, `"transcript"`) {
		t.Fatal("maintainer first request evicted transcript at 8 KiB boundary")
	}

	// Positive controls on explicit host and agent reads.
	hv, err := f.engine.ReadThread(ctx, sourceID)
	if err != nil || hv.OverviewStatus != OverviewSummary || hv.NextHint != "" {
		t.Fatalf("explicit host ReadThread: view=%+v err=%v", hv, err)
	}
	pullReader := newTestSession(t, f.engine, "explicit pull")
	rawPull, err := (threadReader{engine: f.engine, sessionID: pullReader.ID, workspace: f.root}).ReadThread(ctx, sourceID, false, -1)
	if err != nil || rawPull.(ThreadView).OverviewStatus != OverviewSummary || rawPull.(ThreadView).NextHint != "" {
		t.Fatalf("explicit agent read_thread: raw=%+v err=%v", rawPull, err)
	}
}

type cr1bPullProvider struct {
	mu           sync.Mutex
	requests     []protocol.ProviderRequest
	rawReqs      []string
	inMemEchoes  []string
	sourceID     string
	liveEchoData string
	step         int
}

func (p *cr1bPullProvider) Model() string { return "cr1b-fake-pull" }

func (p *cr1bPullProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, req)
	raw, _ := json.Marshal(req)
	p.rawReqs = append(p.rawReqs, string(raw))
	for _, e := range req.Echo {
		if !e.IsZero() {
			p.inMemEchoes = append(p.inMemEchoes, string(e.Data()))
		}
	}
	p.step++
	switch p.step {
	case 1:
		args, _ := json.Marshal(map[string]any{"id": p.sourceID})
		return protocol.ProviderResponse{
			Message: protocol.Message{
				Role: "assistant",
				ToolCalls: []protocol.ToolCall{{
					ID:        "cr1b_call_overview",
					Name:      "read_thread",
					Arguments: args,
				}},
			},
			Echo:         protocol.NewEcho("reasoning_content", []byte(p.liveEchoData), 12),
			FinishReason: "tool_calls",
		}, nil
	case 2:
		args, _ := json.Marshal(map[string]any{"id": p.sourceID, "transcript": true})
		return protocol.ProviderResponse{
			Message: protocol.Message{
				Role: "assistant",
				ToolCalls: []protocol.ToolCall{{
					ID:        "cr1b_call_transcript",
					Name:      "read_thread",
					Arguments: args,
				}},
			},
			FinishReason: "tool_calls",
		}, nil
	case 3:
		// Parse nextBefore from previous tool result and issue a before-only call (no "transcript" arg)
		// to verify live-wire before-only parity through internal/toolset.
		var nextBefore int64 = -1
		for _, m := range req.Messages {
			if m.Role == "tool" && m.ToolCallID == "cr1b_call_transcript" {
				var tv struct {
					Transcript *struct {
						NextBefore *int64 `json:"nextBefore"`
					} `json:"transcript"`
				}
				if err := json.Unmarshal([]byte(m.Content), &tv); err == nil && tv.Transcript != nil && tv.Transcript.NextBefore != nil {
					nextBefore = *tv.Transcript.NextBefore
				}
			}
		}
		args, _ := json.Marshal(map[string]any{"id": p.sourceID, "before": nextBefore})
		return protocol.ProviderResponse{
			Message: protocol.Message{
				Role: "assistant",
				ToolCalls: []protocol.ToolCall{{
					ID:        "cr1b_call_before_only",
					Name:      "read_thread",
					Arguments: args,
				}},
			},
			FinishReason: "tool_calls",
		}, nil
	default:
		return protocol.ProviderResponse{
			Message:      protocol.Message{Role: "assistant", Content: "Read both pages via CR-1B pull path."},
			FinishReason: "stop",
		}, nil
	}
}

// TestCR1BFakeProviderPullPathE2EBeforeOnlyAndReasoningBoundary verifies the complete live-wire
// Fake Provider loop: overview ("unknown" + fixed NextHint) -> next Provider Request contains them
// -> transcript=true delivers page 1 into Turn 3 request -> before-only call delivers older page 2
// into Turn 4 request -> historical reasoning/echo never leak while live in-memory Echo stays
// ephemeral and absent from persisted consumer storage.
func TestCR1BFakeProviderPullPathE2EBeforeOnlyAndReasoningBoundary(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()

	histReasoning := "HIST_REASONING_SENTINEL_NEVER_LEAK_9911"
	histEcho := "HIST_ECHO_SENTINEL_NEVER_LEAK_9922"
	liveEcho := `{"opaque":"LIVE_ADAPTER_ECHO_EPHEMERAL_9933"}`

	seedCR1BSession(t, engine, session.Session{ID: "cr1b_e2e_src", Goal: "Legacy hollow source", Status: "completed"})
	// Seed >40 messages so transcript=true returns nextBefore and a second before-only page exists.
	seedCR1BRawMessage(t, engine, "cr1b_e2e_src", 1, "assistant",
		fmt.Sprintf(`{"role":"assistant","content":"OLDER_PAGE_FACT_E2E_4401","reasoning":%q,"echo":{"raw":%q}}`, histReasoning, histEcho))
	for seq := int64(2); seq <= 45; seq++ {
		body := fmt.Sprintf("Turn %d message", seq)
		if seq == 45 {
			body = "NEWEST_PAGE_FACT_E2E_4402"
		}
		seedCR1BRawMessage(t, engine, "cr1b_e2e_src", seq, "assistant",
			fmt.Sprintf(`{"role":"assistant","content":%q,"reasoning":%q}`, body, histReasoning))
	}

	consumer := newTestSession(t, engine, "cr1b e2e consumer")
	prov := &cr1bPullProvider{sourceID: "cr1b_e2e_src", liveEchoData: liveEcho}
	ref := bindRef(engine, "c", prov)

	res, err := engine.RunAgent(ctx, consumer.ID, AgentOptions{
		ModelRef: ref,
		Input:    "Inspect prior thread cr1b_e2e_src",
		MaxSteps: 6,
	})
	if err != nil || res.Status != "completed" {
		t.Fatalf("RunAgent: res=%+v err=%v", res, err)
	}
	if len(prov.rawReqs) != 4 {
		t.Fatalf("expected 4 provider turns, got %d", len(prov.rawReqs))
	}

	findToolPayload := func(req protocol.ProviderRequest, callID string) map[string]any {
		t.Helper()
		for _, m := range req.Messages {
			if m.Role == "tool" && m.ToolCallID == callID {
				var out map[string]any
				if err := json.Unmarshal([]byte(m.Content), &out); err != nil {
					t.Fatalf("unmarshal tool %s payload: %v", callID, err)
				}
				return out
			}
		}
		t.Fatalf("missing tool result %s in ProviderRequest", callID)
		return nil
	}
	// Turn 2 request MUST include overviewStatus="unknown" and fixed nextHint from Turn 1 tool result.
	ovPayload := findToolPayload(prov.requests[1], "cr1b_call_overview")
	if ovPayload["id"] != "cr1b_e2e_src" || ovPayload["overviewStatus"] != OverviewUnknown || ovPayload["nextHint"] != unknownOverviewNextHint {
		t.Fatalf("Turn 2 overview tool payload mismatch: %+v", ovPayload)
	}
	// Turn 3 request MUST include newest transcript page content inside decoded transcript field and omit nextHint.
	trPayload := findToolPayload(prov.requests[2], "cr1b_call_transcript")
	trJSON, _ := json.Marshal(trPayload["transcript"])
	if trPayload["id"] != "cr1b_e2e_src" || !strings.Contains(string(trJSON), "NEWEST_PAGE_FACT_E2E_4402") {
		t.Fatalf("Turn 3 transcript=true payload missing id or newest fact: id=%v transcript=%s", trPayload["id"], string(trJSON))
	}
	if _, hasHint := trPayload["nextHint"]; hasHint || trPayload["overviewStatus"] != OverviewUnknown {
		t.Fatalf("Turn 3 transcript=true tool payload unexpected hint/status: %+v", trPayload)
	}
	// Turn 4 request MUST include older page content inside decoded transcript field from before-only call and omit nextHint.
	beforePayload := findToolPayload(prov.requests[3], "cr1b_call_before_only")
	beforeJSON, _ := json.Marshal(beforePayload["transcript"])
	if beforePayload["id"] != "cr1b_e2e_src" || !strings.Contains(string(beforeJSON), "OLDER_PAGE_FACT_E2E_4401") {
		t.Fatalf("Turn 4 before-only payload missing id or older fact: id=%v transcript=%s", beforePayload["id"], string(beforeJSON))
	}
	if _, hasHint := beforePayload["nextHint"]; hasHint || beforePayload["overviewStatus"] != OverviewUnknown {
		t.Fatalf("Turn 4 before-only tool payload unexpected hint/status: %+v", beforePayload)
	}
	// Historical reasoning & echo sentinels must NEVER appear in ANY serialized ProviderRequest or in-memory Echo.
	for i, raw := range prov.rawReqs {
		if strings.Contains(raw, histReasoning) || strings.Contains(raw, histEcho) {
			t.Fatalf("Turn %d serialized ProviderRequest leaked historical reasoning/echo", i+1)
		}
		if strings.Contains(raw, "LIVE_ADAPTER_ECHO_EPHEMERAL_9933") {
			t.Fatalf("Turn %d serialized ProviderRequest unexpectedly serialized live Echo", i+1)
		}
	}
	// Legitimate live adapter Echo MUST have been passed in-memory on Turn 2+ without leaking historical echo.
	foundLiveEcho := false
	for _, e := range prov.inMemEchoes {
		if strings.Contains(e, histEcho) || strings.Contains(e, histReasoning) {
			t.Fatalf("in-memory Echo leaked historical sentinel: %s", e)
		}
		if e == liveEcho {
			foundLiveEcho = true
		}
	}
	if !foundLiveEcho {
		t.Fatal("expected legitimate live adapter Echo in in-memory ProviderRequest")
	}
	// Consumer persisted SQLite messages must contain zero historical reasoning/echo AND zero live Echo.
	persisted, err := engine.store.MessagesBefore(ctx, consumer.ID, -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range persisted {
		s := string(row.JSON)
		if strings.Contains(s, histReasoning) || strings.Contains(s, histEcho) || strings.Contains(s, "LIVE_ADAPTER_ECHO_EPHEMERAL_9933") {
			t.Fatalf("persisted consumer msg seq=%d leaked hidden reasoning/echo", row.Seq)
		}
	}
}

type cr1bBatchProvider struct {
	mu    sync.Mutex
	calls []protocol.ToolCall
	done  bool
}

func (p *cr1bBatchProvider) Model() string { return "cr1b-batch" }
func (p *cr1bBatchProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.done {
		p.done = true
		return protocol.ProviderResponse{
			Message:      protocol.Message{Role: "assistant", ToolCalls: p.calls},
			FinishReason: "tool_calls",
		}, nil
	}
	return protocol.ProviderResponse{
		Message:      protocol.Message{Role: "assistant", Content: "Batch complete."},
		FinishReason: "stop",
	}, nil
}

// TestCR1BProvenancePrivacyDeletionAndColdResumePairing verifies batched tool calls, exact
// unique ordered persisted call/result pairing before and after cold Engine reopen + resume,
// recall non-regression, and privacy deletion fencing derived readers.
func TestCR1BProvenancePrivacyDeletionAndColdResumePairing(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	seedCR1BSession(t, engine, session.Session{ID: "cr1b_p_sum", Goal: "Alpha summary token", Status: "completed", Final: cr1bStrPtr("Summary final")})
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_p_unk", Goal: "Beta unknown token", Status: "completed"})
	seedCR1BRawMessage(t, engine, "cr1b_p_unk", 1, "assistant", `{"role":"assistant","content":"Beta transcript body"}`)
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_p_wth", Goal: "Gamma fenced", Status: "failed"})
	if _, err := engine.RevokeSource(ctx, SourceSession, "cr1b_p_wth", "fenced_before_batch"); err != nil {
		t.Fatal(err)
	}

	consumer := newTestSession(t, engine, "batch consumer")
	batchCalls := []protocol.ToolCall{
		{ID: "b_sum", Name: "read_thread", Arguments: json.RawMessage(`{"id":"cr1b_p_sum"}`)},
		{ID: "b_unk", Name: "read_thread", Arguments: json.RawMessage(`{"id":"cr1b_p_unk"}`)},
		{ID: "b_wth", Name: "read_thread", Arguments: json.RawMessage(`{"id":"cr1b_p_wth"}`)},
		{ID: "b_tr", Name: "read_thread", Arguments: json.RawMessage(`{"id":"cr1b_p_unk","transcript":true}`)},
	}
	prov := &cr1bBatchProvider{calls: batchCalls}
	ref := bindRef(engine, "a", prov)
	res, err := engine.RunAgent(ctx, consumer.ID, AgentOptions{ModelRef: ref, Input: "Run batch read_thread", MaxSteps: 4})
	if err != nil || res.Status != "completed" {
		t.Fatalf("batch RunAgent: res=%+v err=%v", res, err)
	}

	// Recall non-regression: summary & unknown sessions remain recallable; fenced session excluded.
	hits, err := engine.Recall(ctx, "Alpha Beta Gamma", 8, consumer.ID)
	if err != nil {
		t.Fatal(err)
	}
	seenHits := map[string]bool{}
	for _, h := range hits {
		seenHits[h.ID] = true
	}
	if !seenHits["cr1b_p_sum"] || !seenHits["cr1b_p_unk"] || seenHits["cr1b_p_wth"] {
		t.Fatalf("unexpected recall hits: %+v", hits)
	}

	// Cold reopen Engine and verify exact unique ordered persisted call/result pairing BEFORE & AFTER resume.
	engine.Close()
	reopened, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	assertPairs := func(phase string) {
		msgs, err := reopened.store.MessagesBefore(ctx, consumer.ID, -1, 100)
		if err != nil {
			t.Fatalf("%s MessagesBefore: %v", phase, err)
		}
		callSeqs, resSeqs := map[string][]int64{}, map[string][]int64{}
		for _, row := range msgs {
			var m protocol.Message
			if err := json.Unmarshal(row.JSON, &m); err != nil {
				t.Fatalf("%s unmarshal seq=%d: %v", phase, row.Seq, err)
			}
			for _, c := range m.ToolCalls {
				callSeqs[c.ID] = append(callSeqs[c.ID], row.Seq)
			}
			if m.Role == "tool" && m.ToolCallID != "" {
				resSeqs[m.ToolCallID] = append(resSeqs[m.ToolCallID], row.Seq)
			}
		}
		if len(callSeqs) != 4 || len(resSeqs) != 4 {
			t.Fatalf("%s unexpected pair map cardinality: calls=%d results=%d", phase, len(callSeqs), len(resSeqs))
		}
		for _, id := range []string{"b_sum", "b_unk", "b_wth", "b_tr"} {
			if len(callSeqs[id]) != 1 || len(resSeqs[id]) != 1 || callSeqs[id][0] >= resSeqs[id][0] {
				t.Fatalf("%s pair %s invalid: calls=%v results=%v", phase, id, callSeqs[id], resSeqs[id])
			}
		}
	}
	assertPairs("before-resume")

	resumeProv := &countingProvider{}
	resumeRef := bindRef(reopened, "a", resumeProv)
	resumed, err := reopened.RunAgent(ctx, consumer.ID, AgentOptions{ModelRef: resumeRef, Input: "Continue after reopen", MaxSteps: 2})
	if err != nil || resumed.Status != "completed" || resumeProv.calls.Load() != 1 {
		t.Fatalf("resumed run: res=%+v err=%v calls=%d", resumed, err, resumeProv.calls.Load())
	}
	assertPairs("after-resume")

	// Privacy deletion of read source cr1b_p_unk fences the derived consumer cleanly and blocks admission.
	if _, err := reopened.DeleteSession(ctx, "cr1b_p_unk", WorktreeCleanup{}); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := reopened.ReadThread(ctx, "cr1b_p_unk"); err == nil || !strings.Contains(err.Error(), "no thread") {
		t.Fatalf("deleted session should return not-found error, got %v", err)
	}
	cv, err := reopened.ReadThread(ctx, consumer.ID)
	if err != nil {
		t.Fatalf("ReadThread(derived consumer): %v", err)
	}
	if !cv.Withdrawn || cv.OverviewStatus != OverviewWithheld || cv.NextHint != "" || cv.Goal != "" {
		t.Fatalf("derived consumer after source deletion: %+v, want withdrawn/withheld", cv)
	}
	blocked := &countingProvider{}
	blockedRef := bindRef(reopened, "a", blocked)
	if _, err := reopened.RunAgent(ctx, consumer.ID, AgentOptions{ModelRef: blockedRef, Input: "after deletion", MaxSteps: 2}); !errors.Is(err, session.ErrFenced) || blocked.calls.Load() != 0 {
		t.Fatalf("admission barrier after privacy deletion: err=%v calls=%d, want ErrFenced and 0 calls", err, blocked.calls.Load())
	}
}

// TestCR1BExitFenceBarriersConcurrentRevocationCancellationAndDBError verifies deterministic
// fresh exit-path source-fence checks across summary, unknown, and transcript=true returns,
// fail-closed cancellation and DB errors, and genuine concurrent goroutine reads under -race.
func TestCR1BExitFenceBarriersConcurrentRevocationCancellationAndDBError(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	reader := newTestSession(t, engine, "fence reader")
	agentReader := threadReader{engine: engine, sessionID: reader.ID, workspace: root}
	t.Cleanup(func() { cr1bBeforeExitFenceCheck.Store(nil) })

	// 1. Deterministic exit-fence revocation across ALL three explicit read shapes:
	//    (a) summary overview, (b) unknown overview, (c) unknown + transcript=true.
	fenceCases := []struct {
		id         string
		status     string
		final      *string
		transcript bool
	}{
		{"cr1b_ef_summary", "completed", cr1bStrPtr("Sensitive summary"), false},
		{"cr1b_ef_unknown", "failed", nil, false},
		{"cr1b_ef_page", "paused", nil, true},
	}
	for _, tc := range fenceCases {
		seedCR1BSession(t, engine, session.Session{ID: tc.id, Goal: "Sensitive goal", Status: tc.status, Final: tc.final})
		seedCR1BRawMessage(t, engine, tc.id, 1, "assistant", `{"role":"assistant","content":"Sensitive transcript body"}`)

		var fired atomic.Bool
		hook := func() {
			if fired.CompareAndSwap(false, true) {
				if _, err := engine.RevokeSource(context.Background(), SourceSession, tc.id, "mid_read_exit_fence"); err != nil {
					t.Errorf("RevokeSource(%s): %v", tc.id, err)
				}
			}
		}
		cr1bBeforeExitFenceCheck.Store(&hook)

		raw, err := agentReader.ReadThread(ctx, tc.id, tc.transcript, -1)
		cr1bBeforeExitFenceCheck.Store(nil)
		if err != nil {
			t.Fatalf("%s mid-read revoked returned unexpected error: %v", tc.id, err)
		}
		v := raw.(ThreadView)
		if !fired.Load() || !v.Withdrawn || v.Status != tc.status || v.OverviewStatus != OverviewWithheld ||
			v.NextHint != "" || v.Goal != "" || v.Final != "" || v.Transcript != nil || v.Evidence != nil {
			t.Fatalf("%s exit fence view invalid: fired=%v view=%+v", tc.id, fired.Load(), v)
		}
	}

	// 2. Deterministic cancellation immediately before exit SessionWithdrawn -> returns context.Canceled, never "unknown".
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_cancel_target", Goal: "Cancel test", Status: "active"})
	cctx, cancel := context.WithCancel(ctx)
	cancelHook := func() { cancel() }
	cr1bBeforeExitFenceCheck.Store(&cancelHook)
	cv, cerr := engine.ReadThread(cctx, "cr1b_cancel_target")
	cr1bBeforeExitFenceCheck.Store(nil)
	if !errors.Is(cerr, context.Canceled) || cv.OverviewStatus != "" || cv.Goal != "" {
		t.Fatalf("mid-read cancel: view=%+v err=%v, want context.Canceled with empty view", cv, cerr)
	}

	// 3. Genuine 8-goroutine concurrent readers racing live RevokeSource under -race.
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_conc_sum", Goal: "Conc sum", Status: "completed", Final: cr1bStrPtr("Done")})
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_conc_unk", Goal: "Conc unk", Status: "active"})
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_conc_race", Goal: "Conc race", Status: "active"})
	seedCR1BRawMessage(t, engine, "cr1b_conc_race", 1, "assistant", `{"role":"assistant","content":"RACE_BODY"}`)

	var (
		wg             sync.WaitGroup
		start          = make(chan struct{})
		revokedDone    = make(chan struct{})
		postFenceReads atomic.Int64
	)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for j := 0; j < 5; j++ {
				if v, err := engine.ReadThread(ctx, "cr1b_conc_sum"); err != nil || v.OverviewStatus != OverviewSummary || v.NextHint != "" {
					t.Errorf("worker %d conc_sum: v=%+v err=%v", worker, v, err)
				}
				if raw, err := agentReader.ReadThread(ctx, "cr1b_conc_unk", false, -1); err != nil || raw.(ThreadView).OverviewStatus != OverviewUnknown || raw.(ThreadView).NextHint != unknownOverviewNextHint {
					t.Errorf("worker %d conc_unk: raw=%+v err=%v", worker, raw, err)
				}
				v, err := engine.ReadThread(ctx, "cr1b_conc_race")
				if err != nil {
					if !errors.Is(err, session.ErrFenced) {
						t.Errorf("worker %d conc_race unexpected err: %v", worker, err)
					}
					continue
				}
				if v.Withdrawn {
					if v.OverviewStatus != OverviewWithheld || v.NextHint != "" || v.Goal != "" || v.Status != "active" {
						t.Errorf("worker %d conc_race invalid withheld: %+v", worker, v)
					}
				} else if v.OverviewStatus != OverviewUnknown || v.Status != "active" || v.NextHint != "" {
					t.Errorf("worker %d conc_race invalid pre-revoke: %+v", worker, v)
				}
			}
			<-revokedDone
			v, err := engine.ReadThread(ctx, "cr1b_conc_race")
			if err != nil || !v.Withdrawn || v.OverviewStatus != OverviewWithheld || v.NextHint != "" || v.Goal != "" || v.Status != "active" {
				t.Errorf("worker %d post-revoke conc_race: v=%+v err=%v", worker, v, err)
			} else {
				postFenceReads.Add(1)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		if _, err := engine.RevokeSource(ctx, SourceSession, "cr1b_conc_race", "concurrent_revoke"); err != nil {
			t.Errorf("concurrent RevokeSource: %v", err)
		}
		close(revokedDone)
	}()
	close(start)
	wg.Wait()
	if postFenceReads.Load() < 8 {
		t.Fatalf("expected >=8 post-revoke withheld reads, got %d", postFenceReads.Load())
	}

	// 4. Closed-store DB error -> returns real error, never degrades to "unknown".
	errEngine, _ := gitEngine(t)
	seedCR1BSession(t, errEngine, session.Session{ID: "cr1b_db_err", Goal: "DB err", Status: "active"})
	errEngine.Close()
	if v, err := errEngine.ReadThread(ctx, "cr1b_db_err"); err == nil || v.OverviewStatus != "" {
		t.Fatalf("closed store ReadThread: view=%+v err=%v, want non-nil error", v, err)
	}
}

// TestCR1BCutOnlyStructuredFinalAndEllipsisControls is the regression test for WP1-SOL-01:
// verifies that a generated Cut ellipsis ("…") on an otherwise whitespace-only projected Final
// never promotes OverviewStatus to "summary" or suppresses the Agent's NextHint, while literal
// authored ellipses and substantive cut Finals remain "summary" and the displayed Final/plain
// readThread projection stay byte-identical.
func TestCR1BCutOnlyStructuredFinalAndEllipsisControls(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()

	reader := newTestSession(t, engine, "cut final reader")
	agentReader := threadReader{engine: engine, sessionID: reader.ID, workspace: root}

	// Case 1 (exact WP1-SOL-01 reproducer): 683 U+3000 IDEOGRAPHIC SPACE (2,049 UTF-8 bytes)
	// survives SQLite substr(..., 1, 2048) chars and gets cut by threadctx.Cut(2048) to 681 U+3000 + "…".
	ws683 := strings.Repeat("\u3000", 683)
	wantCutWS681 := strings.Repeat("\u3000", 681) + "…"
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_cut_ws683", Goal: "Cut whitespace final", Status: "completed", Final: cr1bStrPtr(ws683)})

	hv683, err := engine.ReadThread(ctx, "cr1b_cut_ws683")
	if err != nil {
		t.Fatalf("host ReadThread(cr1b_cut_ws683): %v", err)
	}
	if hv683.Final != wantCutWS681 {
		t.Fatalf("host cr1b_cut_ws683 displayed Final len=%d, want preserved cut len=%d", len(hv683.Final), len(wantCutWS681))
	}
	if hv683.OverviewStatus != OverviewUnknown || hv683.NextHint != "" {
		t.Fatalf("host cr1b_cut_ws683: overview=%q hint=%q, want unknown with empty hint", hv683.OverviewStatus, hv683.NextHint)
	}
	rawAv683, err := agentReader.ReadThread(ctx, "cr1b_cut_ws683", false, -1)
	if err != nil {
		t.Fatalf("agent ReadThread(cr1b_cut_ws683): %v", err)
	}
	av683 := rawAv683.(ThreadView)
	if av683.Final != wantCutWS681 || av683.OverviewStatus != OverviewUnknown || av683.NextHint != unknownOverviewNextHint {
		t.Fatalf("agent cr1b_cut_ws683: finalLen=%d overview=%q hint=%q, want unknown + fixed hint", len(av683.Final), av683.OverviewStatus, av683.NextHint)
	}
	// Plain readThread (maintenance path) preserves displayed Final and omits CR-1B fields.
	plain683, err := engine.readThread(ctx, "cr1b_cut_ws683", root, false, transcriptRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if plain683.Final != wantCutWS681 || plain683.OverviewStatus != "" || plain683.NextHint != "" {
		t.Fatalf("plain readThread(cr1b_cut_ws683): finalLen=%d overview=%q hint=%q", len(plain683.Final), plain683.OverviewStatus, plain683.NextHint)
	}

	// Case 2: 682 U+3000 + "ABC" (2,049 UTF-8 bytes) — all visible non-whitespace bytes ("ABC") are cut off,
	// leaving only 681 U+3000 + synthetic "…". Must also classify as "unknown" + Agent hint.
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_cut_ws682_abc", Goal: "Tail cut off", Status: "completed", Final: cr1bStrPtr(strings.Repeat("\u3000", 682) + "ABC")})
	hv682, err := engine.ReadThread(ctx, "cr1b_cut_ws682_abc")
	if err != nil {
		t.Fatal(err)
	}
	if hv682.Final != wantCutWS681 || hv682.OverviewStatus != OverviewUnknown || hv682.NextHint != "" {
		t.Fatalf("host cr1b_cut_ws682_abc: finalLen=%d overview=%q hint=%q", len(hv682.Final), hv682.OverviewStatus, hv682.NextHint)
	}
	rawAv682, err := agentReader.ReadThread(ctx, "cr1b_cut_ws682_abc", false, -1)
	if err != nil {
		t.Fatal(err)
	}
	av682 := rawAv682.(ThreadView)
	if av682.OverviewStatus != OverviewUnknown || av682.NextHint != unknownOverviewNextHint {
		t.Fatalf("agent cr1b_cut_ws682_abc: overview=%q hint=%q, want unknown + fixed hint", av682.OverviewStatus, av682.NextHint)
	}

	// Case 3 (positive control A): literal authored "…" (3 bytes, not cut) -> MUST be "summary".
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_authored_ellipsis", Goal: "Literal ellipsis", Status: "completed", Final: cr1bStrPtr("…")})
	if hvEl, err := engine.ReadThread(ctx, "cr1b_authored_ellipsis"); err != nil || hvEl.Final != "…" || hvEl.OverviewStatus != OverviewSummary || hvEl.NextHint != "" {
		t.Fatalf("host literal ellipsis: view=%+v err=%v, want summary", hvEl, err)
	}
	if rawEl, err := agentReader.ReadThread(ctx, "cr1b_authored_ellipsis", false, -1); err != nil || rawEl.(ThreadView).OverviewStatus != OverviewSummary || rawEl.(ThreadView).NextHint != "" {
		t.Fatalf("agent literal ellipsis: raw=%+v err=%v, want summary", rawEl, err)
	}

	// Case 4 (positive control B): 683 authored "…" (2,049 bytes -> cut to 681 authored "…" + synthetic "…") -> MUST be "summary".
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_authored_ellipsis_683", Goal: "Long literal ellipses", Status: "completed", Final: cr1bStrPtr(strings.Repeat("…", 683))})
	if hvEl683, err := engine.ReadThread(ctx, "cr1b_authored_ellipsis_683"); err != nil || hvEl683.OverviewStatus != OverviewSummary || hvEl683.NextHint != "" {
		t.Fatalf("host 683 authored ellipses: overview=%q hint=%q err=%v, want summary", hvEl683.OverviewStatus, hvEl683.NextHint, err)
	}
	if rawEl683, err := agentReader.ReadThread(ctx, "cr1b_authored_ellipsis_683", false, -1); err != nil || rawEl683.(ThreadView).OverviewStatus != OverviewSummary || rawEl683.(ThreadView).NextHint != "" {
		t.Fatalf("agent 683 authored ellipses: raw=%+v err=%v, want summary", rawEl683, err)
	}

	// Case 5 (positive control C): substantive cut Final -> MUST be "summary".
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_substantive_cut", Goal: "Long answer", Status: "completed", Final: cr1bStrPtr("Resolved root cause: " + strings.Repeat("x", 3000))})
	if hvSub, err := engine.ReadThread(ctx, "cr1b_substantive_cut"); err != nil || hvSub.OverviewStatus != OverviewSummary || hvSub.NextHint != "" {
		t.Fatalf("host substantive cut: overview=%q hint=%q err=%v, want summary", hvSub.OverviewStatus, hvSub.NextHint, err)
	}
	if rawSub, err := agentReader.ReadThread(ctx, "cr1b_substantive_cut", false, -1); err != nil || rawSub.(ThreadView).OverviewStatus != OverviewSummary || rawSub.(ThreadView).NextHint != "" {
		t.Fatalf("agent substantive cut: raw=%+v err=%v, want summary", rawSub, err)
	}

	// Case 6: standalone whitespace-only Note stays "unknown" (no Brief/Final/Units/Tasks/Children).
	seedCR1BSession(t, engine, session.Session{ID: "cr1b_ws_note_only", Goal: "Whitespace note", Status: "completed"})
	seedCR1BTaskState(t, engine, "cr1b_ws_note_only", taskstate.State{
		NoteSeq: 1,
		Notes:   []taskstate.Note{{ID: "n1", Text: " \t\n\u3000 ", By: taskstate.ByUser, At: time.Now().UTC()}},
	})
	if hvWN, err := engine.ReadThread(ctx, "cr1b_ws_note_only"); err != nil || hvWN.OverviewStatus != OverviewUnknown || hvWN.NextHint != "" {
		t.Fatalf("host whitespace-only note: overview=%q hint=%q err=%v, want unknown", hvWN.OverviewStatus, hvWN.NextHint, err)
	}
	if rawWN, err := agentReader.ReadThread(ctx, "cr1b_ws_note_only", false, -1); err != nil || rawWN.(ThreadView).OverviewStatus != OverviewUnknown || rawWN.(ThreadView).NextHint != unknownOverviewNextHint {
		t.Fatalf("agent whitespace-only note: raw=%+v err=%v, want unknown+hint", rawWN, err)
	}
}
