package eca

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestL1GitBlobAndBoundedReadWindowFix(t *testing.T) {
	// Pure-Go Git blob OID of "hello\n" is the canonical SHA-1 ce013625030ba8dba906f756967f9e9ca394464a.
	got := GitBlobSHA1([]byte("hello\n"))
	const want = "ce013625030ba8dba906f756967f9e9ca394464a"
	if got != want {
		t.Fatalf("GitBlobSHA1 mismatch: got %s, want %s", got, want)
	}

	// CE-03 counterexample: needle sits at byte 5600 (outside head 4 KiB window!).
	longOut := strings.Repeat("routine log line ok\n", 280) + "FATAL_NEEDLE_XYZZY_9911: checksum failed\n" + strings.Repeat("tail\n", 40)
	headShown, headTrunc, _, _ := ProjectBoundedRead(longOut, []string{"fatal_needle_xyzzy_9911"}, DefaultBoundedReadBytes, false)
	if !headTrunc || strings.Contains(headShown, "FATAL_NEEDLE_XYZZY_9911") {
		t.Fatalf("expected naive head truncation to drop byte-5600 needle")
	}
	centeredShown, centTrunc, _, off := ProjectBoundedRead(longOut, []string{"fatal_needle_xyzzy_9911"}, DefaultBoundedReadBytes, true)
	if !centTrunc || !strings.Contains(centeredShown, "FATAL_NEEDLE_XYZZY_9911") || off == 0 {
		t.Fatalf("CE-03 fix failed: centered 4 KiB read must keep byte-5600 needle visible (offset=%d)", off)
	}
}

func TestL1ConcurrentFenceSwapRaceClean(t *testing.T) {
	makeSess := func(id, body string) *corpus.Session {
		s := &corpus.Session{
			ID:      id,
			Harness: corpus.HarnessLC,
			Msgs: []protocol.Message{
				{Role: "user", Content: "fix " + id},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"test"}`)}}},
				{Role: "tool", ToolCallID: "c1", Name: "bash", Content: body},
			},
			Seqs: []int64{1, 2, 3},
		}
		s.Thread.ID = id
		s.Thread.Goal = "fix " + id
		s.Finish()
		return s
	}
	ss := []*corpus.Session{
		makeSess("s1", "error: unique_alpha_token in s1"),
		makeSess("s2", "error: unique_beta_token in s2"),
	}
	idx := NewNavIndex(NavConfig{CenteredWindow: true}, ss, nil, nil, 1)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_, _ = idx.Navigate(context.Background(), "unique_alpha_token", func(sid string) bool { return true })
		}
	}()
	go func() {
		defer wg.Done()
		for i := uint64(2); i <= 20; i++ {
			idx.Rebuild(ss, nil, map[string]bool{"s1": true}, i)
		}
	}()
	wg.Wait()

	// After s1 is fenced, Navigate MUST NEVER return s1 (s2 may still match shared tokens "unique"/"token").
	res, err := idx.Navigate(context.Background(), "unique_alpha_token", func(sid string) bool { return sid != "s1" })
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range res.Raw {
		if h.SessionID == "s1" {
			t.Fatalf("fenced session s1 leaked after epoch bump: %+v", h)
		}
	}
	resAlpha, err := idx.Navigate(context.Background(), "alpha", func(sid string) bool { return sid != "s1" })
	if err != nil {
		t.Fatal(err)
	}
	if len(resAlpha.Raw) != 0 {
		t.Fatalf("expected 0 hits for s1-only term after fence bump, got %+v", resAlpha.Raw)
	}
}

type mockEpistemicWorld struct {
	files        map[string]belief.FileState
	checks       map[string]belief.CheckState
	revoked      map[string]bool
	versions     map[string]string
	obsExists    map[string]bool
	privacyFence map[string]bool
}

func (w *mockEpistemicWorld) File(p string) belief.FileState     { return w.files[p] }
func (w *mockEpistemicWorld) Check(id string) belief.CheckState  { return w.checks[id] }
func (w *mockEpistemicWorld) Revoked(k string) bool              { return w.revoked[k] }
func (w *mockEpistemicWorld) Version(id string) (string, bool)   { v, ok := w.versions[id]; return v, ok }
func (w *mockEpistemicWorld) ObsExists(ref string) bool          { return w.obsExists[ref] }
func (w *mockEpistemicWorld) SessionPrivacyFenced(s string) bool { return w.privacyFence[s] }

func TestL2PrivacyVsLogicalSupportSeparationAndCE09(t *testing.T) {
	w := &mockEpistemicWorld{
		files: map[string]belief.FileState{
			"f1.go": {Exists: true, Hashable: true, Blob: "drifted"}, // episode 1 file changed (logical drift)
			"f2.go": {Exists: true, Hashable: true, Blob: "ok"},      // episode 2 file still holds
		},
		obsExists:    map[string]bool{"s1:5": true, "s2:5": true},
		versions:     map[string]string{"multi_drift": "v1", "multi_priv": "v1", "empty": "v1", "orphan": "v1", "pos": "v1", "neg": "v1"},
		privacyFence: map[string]bool{"s_purged": true},
	}
	w.obsExists["s_purged:5"] = true

	items := []EpistemicItem{
		// 1. Multi-source logical drift only (f1 drifted, f2 holds, neither session privacy-fenced):
		//    Logical = Applicable, Privacy = Clear -> Usable = true!
		{
			ID: "multi_drift", Version: "v1", ProvenanceSessions: []string{"s1", "s2"},
			Justifications: [][]belief.Locator{
				{{Kind: belief.Obs, Ref: "s1:5"}, {Kind: belief.File, Ref: "f1.go", Pin: "ok"}},
				{{Kind: belief.Obs, Ref: "s2:5"}, {Kind: belief.File, Ref: "f2.go", Pin: "ok"}},
			},
		},
		// 2. Multi-source where s_purged is PRIVACY-FENCED while s2 still logically holds (§6 HARD INVARIANT!):
		//    Logical = Applicable, Privacy = PrivacyWithheld -> Usable MUST BE FALSE!
		{
			ID: "multi_priv", Version: "v1", ProvenanceSessions: []string{"s_purged", "s2"},
			Justifications: [][]belief.Locator{
				{{Kind: belief.Obs, Ref: "s_purged:5"}},
				{{Kind: belief.Obs, Ref: "s2:5"}, {Kind: belief.File, Ref: "f2.go", Pin: "ok"}},
			},
		},
		// 3. CE-09 empty support -> LogicUnsupported (NEVER Applicable!).
		{ID: "empty", Version: "v1", Justifications: nil},
		// 4. CE-09 orphan non-existent observation -> LogicUnknown (NEVER Applicable!).
		{ID: "orphan", Version: "v1", Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "ghost:99"}}}},
		// 5. Contradiction on ClaimKey "port_8080": both grounded Applicable -> BOTH LogicConflicted!
		{ID: "pos", Version: "v1", ClaimKey: "port_8080", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f2.go", Pin: "ok"}}}},
		{ID: "neg", Version: "v1", ClaimKey: "port_8080", Polarity: -1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f2.go", Pin: "ok"}}}},
	}
	g, err := NewEpistemicGraph(items, true)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := EvalBoundedDNFWithPrivacy(g, w)

	if !v["multi_drift"].Usable || v["multi_drift"].Logical != LogicApplicable {
		t.Fatalf("expected multi_drift to stay usable via corroborating f2, got %+v", v["multi_drift"])
	}
	if v["multi_priv"].Privacy != PrivacyWithheld || v["multi_priv"].Usable {
		t.Fatalf("§6 PRIVACY VIOLATION: multi_priv MUST be PrivacyWithheld/Usable=false even though s2 logically holds! got %+v", v["multi_priv"])
	}
	if v["empty"].Logical != LogicUnsupported || v["empty"].Usable {
		t.Fatalf("CE-09 regression: empty support must be LogicUnsupported, got %+v", v["empty"])
	}
	if v["orphan"].Logical != LogicUnknown || v["orphan"].Usable {
		t.Fatalf("CE-09 regression: non-existent Obs must be LogicUnknown, got %+v", v["orphan"])
	}
	if v["pos"].Logical != LogicConflicted || v["neg"].Logical != LogicConflicted {
		t.Fatalf("expected symmetric LogicConflicted on pos/neg, got pos=%+v neg=%+v", v["pos"], v["neg"])
	}

	// Verify combinatorial bound guard rejects > MaxDNFClauses.
	tooMany := make([][]belief.Locator, MaxDNFClauses+1)
	for i := range tooMany {
		tooMany[i] = []belief.Locator{{Kind: belief.File, Ref: "f2.go", Pin: "ok"}}
	}
	if _, err := NewEpistemicGraph([]EpistemicItem{{ID: "boom", Version: "v1", Justifications: tooMany}}, true); !errors.Is(err, ErrSupportBoundExceeded) {
		t.Fatalf("expected ErrSupportBoundExceeded, got %v", err)
	}
}

func TestHintChannelInvariantsAndKVCacheCostParadox(t *testing.T) {
	// Owner §8 / P5-MEM-10: Locator-only hint carries zero historical source prose on disk!
	locEnv := BuildLocatorHintEnvelope("call_nw", "precedent_locator", []HintLocator{{SessionID: "secret_src_sess", FirstSeq: 4, LastSeq: 4}}, 4, "class=timeout", 2)

	legacy := AuditChannelInvariants(ChannelLegacyHookAppend, locEnv)
	if legacy.ReceiptNotesIntact || legacy.ID10RevokePropagates || legacy.PurgeRemovesAllCopies || legacy.NonReindexedAsRawFact {
		t.Fatalf("expected legacy hook append to fail ReceiptNotes/ID-10/Purge/NonReindex invariants, got %+v", legacy)
	}
	imm := AuditChannelInvariants(ChannelImmutableSideNotice, locEnv)
	if !imm.AllDF6InvariantsPass || !imm.LocatorOnlyNoPersistedProse {
		t.Fatalf("expected Locator-only ImmutableSideNotice to pass ALL DF-6 invariants, got %+v", imm)
	}

	// Verify KV-cache paradox: deleting a mid-prefix TTL hint invalidates the cached prefix and
	// costs MORE real USD than keeping an uncached tail hint!
	midCost := SimulateChannelEconomics(ChannelMidPrefixEphemeralTTL, 40, 16000, 2800, []int{5, 15, 25}, 280, 2, false, DefaultCachePricing)
	tailCost := SimulateChannelEconomics(ChannelUncachedTailTypedHint, 40, 16000, 2800, []int{5, 15, 25}, 280, 2, false, DefaultCachePricing)
	if midCost.CacheInvalidations == 0 || tailCost.CacheInvalidations != 0 {
		t.Fatalf("expected mid-prefix TTL invalidations > 0 and tail == 0; got mid=%d tail=%d", midCost.CacheInvalidations, tailCost.CacheInvalidations)
	}
	if midCost.EstimatedInputCostUSD <= tailCost.EstimatedInputCostUSD {
		t.Fatalf("expected mid-prefix TTL cost ($%.6f) > uncached tail cost ($%.6f) due to cache busting", midCost.EstimatedInputCostUSD, tailCost.EstimatedInputCostUSD)
	}
}

func TestL4DiagnosticRepairSchemaClosedLoopAndConfounding(t *testing.T) {
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "Traceback (most recent call last):\n  File \"t.py\", line 1\nModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy']", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "pyproject.toml", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_solver.py", Key: "suite", Value: "passed"}

	ep, ok := ExtractContrastiveEpisode("sess_origin", calls, pre, ver)
	if !ok {
		t.Fatalf("expected contrastive episode extraction to succeed")
	}
	schema, err := SynthesizeSchema(ep)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}
	// Verify zero-second-store compatibility with LC's existing knowledge.ExperienceProposal!
	prop, err := schema.ToExperienceProposal()
	if err != nil {
		t.Fatalf("ToExperienceProposal failed: %v", err)
	}
	if len(prop.Strategy) < 2 || !strings.HasPrefix(prop.Strategy[0], "PROBE ") {
		t.Fatalf("expected PROBE-first strategy projection, got %+v", prop.Strategy)
	}

	// Counterexample revision preserves evidence, adds AvoidWhen, increments version, never deletes!
	ApplyInterventionalFeedback(&schema, "sess_ce", true, true, false, "conda_offline_env_without_wheel", time.Now().UTC())
	if schema.State != SchemaNeedsRevision || schema.DefinitionVersion != 2 || len(schema.AvoidWhen) != 1 || len(schema.Counterexamples) != 1 {
		t.Fatalf("unexpected counterexample revision state: %+v", schema)
	}

	// Verify Simpson's-paradox confounding proof: observational picks HARMFUL A, interventional picks HELPFUL B!
	conf := SimulateObservationalVsCausalConfounding(20261202, 400)
	if conf.ObservationalSelectorPicked != "Schema_A_HARMFUL" || conf.InterventionalUCBSelected != "Schema_B_HELPFUL" {
		t.Fatalf("expected confounding demonstration (obs=A, int=B), got %+v", conf)
	}
}
