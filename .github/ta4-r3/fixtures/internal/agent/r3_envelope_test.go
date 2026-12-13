package agent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/workflow"
	"github.com/edynasty/LumenCortex/protocol"
	"slices"
	"strings"
	"testing"
)

func TestR3StoredReferenceLineage(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateWithMessage(ctx, session.Session{ID: "r3-ref", Goal: "g", Status: "running"}, protocol.Message{Role: "user", Content: "g"}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", store.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	model := config.ModelRef(strings.Repeat("🚀", 16) + "/" + strings.Repeat("🧠", 48))
	chunks, err := EncodeEnvelopeModelRef(model)
	if err != nil || len(chunks) != 10 {
		t.Fatal("expected ten identity fragments")
	}
	layers := []SystemLayer{{Kind: "global-instructions", Text: "g"}, {Kind: "project-instructions", Text: "p"}, {Kind: "skills", Text: "s"}}
	fixed := append(slices.Clone(chunks), "proj:mode:compact", "sys:prompt:"+shortDigest("base"), "sys:global-instructions:"+shortDigest("g"), "sys:project-instructions:"+shortDigest("p"), "sys:skills:"+shortDigest("s"), "sys:instructions:"+shortDigest("agent-inst"), "ts:v1")
	persist := func(step int, input, expect []string, complete int) {
		t.Helper()
		id := fmt.Sprintf("r3-lineage-%d", step)
		zero := int64(0)
		_, err := store.AdmitRequest(ctx, session.RequestAdmission{RequestID: id, SessionID: "r3-ref", Step: step, Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero, Refs: input, ToolSpecsDigest: digestOf([]byte("[]")), ProjectionVersion: projectionVersion, LineageComplete: true})
		if err != nil {
			t.Fatal(err)
		}
		var raw []byte
		var flag, byteLen int
		if err := db.QueryRowContext(ctx, "SELECT refs_json,length(CAST(refs_json AS BLOB)),lineage_complete FROM request_envelopes WHERE request_id=?", id).Scan(&raw, &byteLen, &flag); err != nil {
			t.Fatal(err)
		}
		var stored []string
		if json.Unmarshal(raw, &stored) != nil || !slices.Equal(stored, expect) || flag != complete || (step != 4 && len(stored) != 128) || byteLen != len(raw) || byteLen > 16384 {
			t.Fatalf("case %d: physical lineage or order changed", step)
		}
		if len(stored) < 3 {
			t.Fatal("empty sqlite ref snapshot")
		}
		t.Logf("r3 sqlite case=%d supplied=%d retained=%d lineage_complete=%d length=%d sha256=%x head=%q tail=%q", step, len(input), len(stored), flag, byteLen, sha256.Sum256(raw), stored[:2], stored[len(stored)-2:])
		if step == 3 {
			if byteLen != 12673 {
				t.Fatalf("stored bytes %d", byteLen)
			}
		} else if decoded, err := DecodeEnvelopeModelRef(stored); err != nil || decoded != model {
			t.Fatal("stored model did not round trip")
		}
	}
	for n := 35; n <= 36; n++ {
		mgr := taskstate.NewWorkUnitManager(nil)
		completed := taskstate.WorkCompleted
		for i := range 50 {
			u, err := mgr.Add(taskstate.WorkUnit{ID: fmt.Sprintf("done-%02d", i), Goal: "done"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.Update(u.ID, taskstate.WorkUnitPatch{Status: &completed}); err != nil {
				t.Fatal(err)
			}
		}
		var refs []taskstate.Reference
		want := []string{"ts:brief"}
		for i := range 64 {
			id := fmt.Sprintf("r%02d", i)
			refs = append(refs, taskstate.Reference{ID: id, Kind: taskstate.RefPath, Target: fmt.Sprintf("f%d.go", i), State: taskstate.RefIncluded})
			want = append(want, "ts:ref:"+id)
		}
		wf, err := workflow.New(&workflow.Definition{ID: "wf", Title: "WF", Entry: "a", Actions: map[string]*workflow.Action{"a": {Title: "A", Terminal: true}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, "ts:workflow")
		for i := range n {
			id := fmt.Sprintf("open-%02d", i)
			if _, err := mgr.Add(taskstate.WorkUnit{ID: id, Goal: "open"}); err != nil {
				t.Fatal(err)
			}
			want = append(want, "ts:unit:"+id)
		}
		state := taskstate.State{Brief: "brief", References: refs}
		state.SetUnits(mgr)
		for i := range 100 {
			id := fmt.Sprintf("t%03d", i)
			state.Tasks = append(state.Tasks, taskstate.Task{ID: id, Objective: "obj"})
			if i >= 90 {
				want = append(want, "ts:task:"+id)
			}
		}
		rendered := taskstate.RenderBlock("g", state, wf)
		if !slices.Equal(want, rendered.ItemRefs) || len(want) != n+76 {
			t.Fatal("rendered references contain omitted units/tasks or lost identities")
		}
		actual := requestRefs(chunks, Options{SystemPrompt: "base", Instructions: "agent-inst"}, layers, ModeCompact, 1, rendered.ItemRefs)
		expected := append(slices.Clone(fixed), want...)
		if !slices.Equal(actual, expected) {
			t.Fatal("admission input order")
		}
		persist(n-34, actual, expected[:128], 36-n)
	}
	long := make([]string, 128)
	for i := range long {
		long[i] = fmt.Sprintf("r%03d:", i) + strings.Repeat("a", 91)
	}
	persist(3, long, long, 1)
	manager := taskstate.NewWorkUnitManager(nil)
	for i := range 40 {
		if _, err := manager.Add(taskstate.WorkUnit{ID: fmt.Sprintf("open-%02d", i), Goal: strings.Repeat("goal-", 80)}); err != nil {
			t.Fatal(err)
		}
	}
	huge := taskstate.State{Brief: strings.Repeat("B", taskstate.MaxBriefBytes), Tasks: []taskstate.Task{{ID: "tail-task", Objective: "truncated-tail-r3"}}}
	huge.SetUnits(manager)
	rb := taskstate.RenderBlock("g", huge, nil)
	if len(rb.Text) != taskstate.MaxBlockBytes || !strings.HasSuffix(rb.Text, "…[truncated]") || strings.Contains(rb.Text, "truncated-tail-r3") || slices.Contains(rb.ItemRefs, "ts:task:tail-task") {
		t.Fatal("tail did not truncate cleanly")
	}
	text := strings.TrimSuffix(rb.Text, "…[truncated]")
	expectedIDs := []string{"ts:brief"}
	for i := range 40 {
		id := fmt.Sprintf("open-%02d", i)
		if strings.Contains(text, id) {
			expectedIDs = append(expectedIDs, "ts:unit:"+id)
		}
	}
	if len(expectedIDs) < 2 || !slices.Equal(rb.ItemRefs, expectedIDs) {
		t.Fatal("truncated block item/offset disagreement")
	}
	actualRefs := requestRefs(chunks, Options{SystemPrompt: "base", Instructions: "agent-inst"}, layers, ModeCompact, 1, rb.ItemRefs)
	expectedRefs := append(slices.Clone(fixed), expectedIDs...)
	persist(4, actualRefs, expectedRefs, 1)
	t.Logf("r3 sqlite omitted tail at cutoff=%d", len(text))
}
func TestR3SQLiteStoredCandidateRecordReplay(t *testing.T) {
	catalog := map[config.ModelRef]Candidate{"p/s": {Ref: "p/s", Context: 32768, Output: 4096, ToolCalling: true}, "p/l": {Ref: "p/l", Context: 200000, Output: 8192, ToolCalling: true}}
	selected, dec := CandidatesDecision("p/s", []config.ModelRef{"p/l"}, catalog, 5000, 4096, nil, nil)
	var input candidatesInputs
	if json.Unmarshal(dec.Inputs, &input) != nil || input.Base != 5000 || input.CompactFixedByModel != nil || len(selected) != 2 || selected[0].Ref != "p/s" || dec.Rule != RuleModelCandidates {
		t.Fatal("not a v1 Base candidate decision")
	}
	ctx := context.Background()
	store, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateWithMessage(ctx, session.Session{ID: "r3-replay", Goal: "ordinary", Status: "running"}, protocol.Message{Role: "user", Content: "ordinary"}); err != nil {
		t.Fatal(err)
	}
	_, newer := CandidatesByStaticPrefixDecision("p/s", []config.ModelRef{"p/l"}, catalog, map[config.ModelRef]int{"p/s": 6000, "p/l": 6000}, map[config.ModelRef]int{"p/s": 2048, "p/l": 12500}, 4096, nil, nil)
	mode, reason, prefix := WindowPrefixDecision("p/s", "", 24000, 26000, 14000, 6000, 2000)
	if prefix.Rule != RuleWindowPrefix || mode != ModeCompact || reason != PrefixReasonFixedPrefixBudget {
		t.Fatal("not a window prefix decision")
	}
	for i, ds := range [][]Decision{{dec}, {newer, prefix}} {
		id := int64(i + 1)
		rec := stepRecord{Step: id, ModelRef: "p/s", Decisions: ds}
		if err := store.AppendStep(ctx, "r3-replay", id, rec); err != nil {
			t.Fatal(err)
		}
		raw, err := store.LatestStep(ctx, "r3-replay")
		var got stepRecord
		if err != nil || json.Unmarshal(raw, &got) != nil || got.Step != id || got.ModelRef != "p/s" || len(got.Decisions) != len(ds) {
			t.Fatal("missing SQLite step")
		}
		var parsed candidatesInputs
		if json.Unmarshal(got.Decisions[0].Inputs, &parsed) != nil || got.Decisions[0].Rule != RuleModelCandidates {
			t.Fatal("missing candidates")
		}
		if i == 0 && (parsed.Base != 5000 || parsed.CompactFixedByModel != nil) {
			t.Fatal("legacy decision changed")
		}
		if i == 1 && (parsed.CompactFixedByModel["p/s"] != 6000 || parsed.CompactFixedByModel["p/l"] != 6000 || got.Decisions[1].Rule != RuleWindowPrefix) {
			t.Fatal("prefix decision changed")
		}
		if err := VerifyStep(raw); err != nil {
			t.Fatal(err)
		}
	}
}
