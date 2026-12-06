package eca

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestPhase5L1ByteAccountingCaseFoldAndMultiFragment(t *testing.T) {
	// Astra P4-02 + OPUS-ECA-02: Kelvin sign U+212A (3B -> 'k' 1B) case-fold offset accuracy.
	x := strings.Repeat("K", 3000) + " samplemarker " + strings.Repeat(".", 150)
	got, trunc, omit, off := ProjectBoundedRead(x, []string{"samplemarker"}, 128, true)
	if !trunc || !utf8.ValidString(got) || !strings.Contains(got, "samplemarker") || len(got)+omit != len(x) {
		t.Fatalf("case_fold_offsets failed: off=%d valid=%t hasMarker=%t len+omit=%d!=%d",
			off, utf8.ValidString(got), strings.Contains(got, "samplemarker"), len(got)+omit, len(x))
	}

	// Astra P4-02 head_byte_accounting: multibyte rune boundary must match len(shown)+omitted==len(x).
	mb := "abc界xyz"
	y, trunc2, n, _ := ProjectBoundedRead(mb, nil, 4, false)
	if !trunc2 || !utf8.ValidString(y) || n+len(y) != len(mb) || y != "abc" {
		t.Fatalf("head_byte_accounting failed: full=%d shown=%q(%d) omitted=%d", len(mb), y, len(y), n)
	}

	// DF-1 multi-fragment: two rare terms separated by 10 KiB both stay visible within 4 KiB budget.
	multi := strings.Repeat("alpha filler line\n", 100) + "RARE_TOKEN_FIRST_7711\n" +
		strings.Repeat("middle filler line\n", 500) + "RARE_TOKEN_SECOND_8822\n" +
		strings.Repeat("tail filler line\n", 100)
	mf, mfTrunc, mfOmit, _, mfFrags := ProjectBoundedReadDetailed(multi, []string{"rare_token_first_7711", "rare_token_second_8822"}, DefaultBoundedReadBytes, true)
	sepBytes := len("\n...\n") * max(0, mfFrags-1)
	if !mfTrunc || len(mf) > DefaultBoundedReadBytes || (len(mf)-sepBytes)+mfOmit != len(multi) {
		t.Fatalf("multi-fragment bounds failed: len=%d sep=%d frags=%d omit=%d total=%d", len(mf), sepBytes, mfFrags, mfOmit, len(multi))
	}
	if !strings.Contains(mf, "RARE_TOKEN_FIRST_7711") || !strings.Contains(mf, "RARE_TOKEN_SECOND_8822") {
		t.Fatalf("DF-1 multi-fragment missed one of two distant anchors")
	}

	// OPUS-ECA-03 / P4-01: "#h:<7hex>" virtual token maps directly to source hex span via StreamSpans.
	hexLog := strings.Repeat("ok line\n", 700) + "commit 9f8e7d6c5b4a3210 failed verification\n"
	hx, _, _, _ := ProjectBoundedRead(hexLog, []string{"#h:9f8e7d6"}, 512, true)
	if !strings.Contains(hx, "9f8e7d6") {
		t.Fatalf("virtual hex alias #h:9f8e7d6 failed to locate source hex span")
	}
}

func TestPhase5L1GenerationMonotoneAndAuthoritativeSourceRead(t *testing.T) {
	// Astra P4-03 generation_monotone: delayed older epoch 3 must not overwrite epoch 4.
	n := NewNavIndex(NavConfig{}, nil, nil, nil, 2)
	n.Rebuild(nil, nil, nil, 4)
	n.Rebuild(nil, nil, nil, 3)
	if n.Epoch() != 4 {
		t.Fatalf("generation_monotone failed: got epoch %d, want 4", n.Epoch())
	}

	// Astra P4-03 source_revision: Navigate must serve current authoritative source content v2.
	s := &corpus.Session{
		ID:   "lab",
		Msgs: []protocol.Message{{Role: "user", Content: "samplemarker value v1"}},
		Seqs: []int64{1},
	}
	s.Thread.ID = s.ID
	n2 := NewNavIndex(NavConfig{CenteredWindow: true}, []*corpus.Session{s}, nil, nil, 1)
	s.Msgs[0].Content = "samplemarker value v2"
	r, err := n2.Navigate(context.Background(), "samplemarker", func(string) bool { return true })
	if err != nil || len(r.Raw) != 1 {
		t.Fatalf("Navigate failed: err=%v raw=%d", err, len(r.Raw))
	}
	if !strings.Contains(r.Raw[0].ShownText, "v2") {
		t.Fatalf("source_revision failed: got stale %q instead of v2", r.Raw[0].ShownText)
	}
	// DF-1: Tier 1 Cues must be empty by default.
	if len(r.Cues) != 0 {
		t.Fatalf("DF-1: expected deprecated Tier 1 Cues empty by default, got %d", len(r.Cues))
	}
}

func TestPhase5L1PartnerHeadPreservesNestedPathsEnvAndTimeoutMode(t *testing.T) {
	// OPUS-ECA-39: nested apply_patch path stays visible.
	patchArgs := json.RawMessage(`{"patches":[{"edits":[{"new_text":"` + strings.Repeat("n", 400) + `","old_text":"` + strings.Repeat("o", 400) + `"}],"path":"internal/target/patch_file.go"}]}`)
	h1, ok := callHeadText("apply_patch", patchArgs)
	if !ok || !strings.Contains(h1, "path: internal/target/patch_file.go") {
		t.Fatalf("OPUS-ECA-39 failed: %q", h1)
	}

	// OPUS-ECA-40: 40 env vars must not push out long cmd heredoc.
	envMap := map[string]string{}
	for i := 0; i < 40; i++ {
		envMap["VAR_"+string(rune('A'+i%26))+string(rune('0'+i/26))] = "shortval"
	}
	payload := map[string]any{
		"env": envMap,
		"cmd": "python3 -c 'print(1)' && " + strings.Repeat("echo long_heredoc_line; ", 12),
	}
	raw2, _ := json.Marshal(payload)
	h2, ok := callHeadText("bash", raw2)
	if !ok || !strings.Contains(h2, "cmd: python3") {
		t.Fatalf("OPUS-ECA-40 failed: env pushed out cmd: %q", h2)
	}

	// Owner Phase 5 §5 hardening: long bash command (>512 B) must STILL retain timeout_sec & mode!
	longCmd := map[string]any{
		"command":     "set -euo pipefail\n" + strings.Repeat("echo build_step_output_padding_line\n", 25),
		"timeout_sec": 15,
		"mode":        "background",
		"env":         envMap,
	}
	raw3, _ := json.Marshal(longCmd)
	h3, ok := callHeadText("bash", raw3)
	if !ok || !strings.Contains(h3, "timeout_sec: 15") || !strings.Contains(h3, "mode: background") || !strings.Contains(h3, "command: set -euo pipefail") {
		t.Fatalf("Phase 5 §5 timeout_sec/mode preservation failed: got %q", h3)
	}
	if len(h3) > PartnerReadBytes {
		t.Fatalf("partner head exceeded PartnerReadBytes: %d > %d", len(h3), PartnerReadBytes)
	}
}

func TestPhase5L1LongLogPassageRankingFlipsOX20AndBatchZero(t *testing.T) {
	// OPUS-ECA-20 / DF-1: a 26 KB log containing BOTH query terms enters TopK=8 ahead of 19 short docs with only 1 term.
	var ss []*corpus.Session
	for i := 0; i < 19; i++ {
		id := "short_" + string(rune('a'+i))
		s := &corpus.Session{
			ID:   id,
			Msgs: []protocol.Message{{Role: "tool", ToolCallID: "c1", Content: "error alpha_term only in short message"}},
			Seqs: []int64{1},
		}
		s.Thread.ID = id
		ss = append(ss, s)
	}
	longBody := strings.Repeat("unrelated compile output line padding filler words\n", 500) +
		"error alpha_term and beta_unique_cause together\n" +
		strings.Repeat("trailing log noise line\n", 50)
	longSess := &corpus.Session{
		ID: "long_target",
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c_long", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest -k target","timeout_sec":30}`)}}},
			{Role: "tool", ToolCallID: "c_long", Name: "bash", Content: longBody},
		},
		Seqs: []int64{1, 2},
	}
	longSess.Thread.ID = "long_target"
	ss = append(ss, longSess)

	idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 8}, ss, nil, nil, 1)
	res, err := idx.Navigate(context.Background(), "alpha_term beta_unique_cause", func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range res.Raw {
		if ev.SessionID == "long_target" {
			found = true
			if !strings.Contains(ev.ShownText, "beta_unique_cause") {
				t.Fatalf("long_target shown text missed needle")
			}
			if !strings.Contains(ev.PartnerText, "pytest -k target") {
				t.Fatalf("OPUS-ECA-23 partner text missing call command: %q", ev.PartnerText)
			}
		}
	}
	if !found {
		t.Fatalf("OPUS-ECA-20 / DF-1 regression: 26 KB long_target buried outside TopK=8")
	}

	// Astra CE-08 batch_zero: row-0 parallel siblings must NOT resolve each other.
	g := &corpus.Session{
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "a", Name: "sample"}, {ID: "b", Name: "sample"}}},
			{Role: "tool", ToolCallID: "a", Content: "failed"},
			{Role: "tool", ToolCallID: "b", Content: "ok"},
		},
		Seqs:  []int64{1, 2, 3},
		Calls: map[string]corpus.CallOutcome{"a": {Known: true}, "b": {Known: true, OK: true}},
	}
	cs := monitor.Calls(g)
	for i := range cs {
		cs[i].Args = "same target"
	}
	if r := attention.Resolve(cs, 0); r.Resolved {
		t.Fatalf("CE-08 batch_zero failed: row-0 siblings Batch=%d and %d reported resolved", cs[0].Batch, cs[1].Batch)
	}
}
