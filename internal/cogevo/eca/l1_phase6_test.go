package eca

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/protocol"
)

func p6ToolSession(id, goal, callID, args, out string) *corpus.Session {
	return &corpus.Session{
		ID: id,
		Msgs: []protocol.Message{
			{Role: "user", Content: goal},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: callID, Name: "bash", Arguments: json.RawMessage(args)}}},
			{Role: "tool", ToolCallID: callID, Name: "bash", Content: out},
		},
		Seqs: []int64{1, 2, 3},
	}
}

// Reproduces P5-MEM-01 & F1-5 (OPUS-ECA-20):
//   - Long log containing BOTH common + rare query terms must rank #1 across ALL inter-term gaps (0..20,000 B).
//   - Scores must come from ONE unified IDF space (short unit score identical to rawIndex BM25).
func TestPhase6L1_P5Mem01_UnifiedIDFAndOX20AllDistances(t *testing.T) {
	for _, gap := range []int{0, 512, 1500, 3000, 8000, 20000} {
		var b strings.Builder
		b.WriteString("Traceback (most recent call last):\nModuleNotFoundError: No module named 'vendor_shim'\n")
		for b.Len() < 90+gap {
			b.WriteString("collecting dependency ... ok\n")
		}
		b.WriteString("E4021 checksum mismatch in wheel cache\n")
		for b.Len() < 26000 {
			b.WriteString("cleanup ok\n")
		}
		var ss []*corpus.Session
		for i := range 20 {
			out := fmt.Sprintf("Traceback (most recent call last):\nModuleNotFoundError: No module named 'pkg_%d'\n", i)
			if i == 0 {
				out = b.String()
			}
			ss = append(ss, p6ToolSession(fmt.Sprintf("s%02d", i), fmt.Sprintf("install step %d", i), "c1", `{"cmd":"pip install ."}`, out))
		}
		idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 20}, ss, nil, nil, 1)
		res, err := idx.Navigate(context.Background(), "ModuleNotFoundError E4021", nil)
		if err != nil || len(res.Raw) == 0 {
			t.Fatalf("gap=%d: Navigate failed err=%v len=%d", gap, err, len(res.Raw))
		}
		if res.Raw[0].SessionID != "s00" {
			rank := slices.IndexFunc(res.Raw, func(e LocatedEvidence) bool { return e.SessionID == "s00" }) + 1
			t.Errorf("P5-MEM-01 gap=%dB: long log s00 ranked %d/20 (score=%.3f) behind %s (score=%.3f)",
				gap, rank, res.Raw[max(rank-1, 0)].Score, res.Raw[0].SessionID, res.Raw[0].Score)
		}
	}

	// Single unified IDF space check (P5-MEM-01 / TestP5Mem23):
	// Score returned by Navigate for a short unit must match rawIndex BM25 (zero dual-space skew).
	long := strings.Repeat("noise filler words line\n", 2000)
	ss := []*corpus.Session{
		p6ToolSession("long", "x", "c1", `{"cmd":"make"}`, long),
		p6ToolSession("short", "y", "c1", `{"cmd":"make"}`, "zqonly short unit text"),
	}
	var units []sessionlog.Unit
	for _, s := range ss {
		units = append(units, sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage)...)
	}
	raw := sessionlog.Build(units, sessionlog.TokensCode, sessionlog.DefaultBM25)
	want := raw.Search("zqonly", 1)[0].Score
	idx := NewNavIndex(NavConfig{TopK: 8}, ss, nil, nil, 1)
	res, _ := idx.Navigate(context.Background(), "zqonly", nil)
	if len(res.Raw) == 0 {
		t.Fatal("fixture failed")
	}
	diff := res.Raw[0].Score - want
	if diff < 0 {
		diff = -diff
	}
	if diff > 1e-6 {
		t.Errorf("P5-MEM-01 dual IDF space skew: Navigate score=%.4f vs single rawIndex BM25=%.4f", res.Raw[0].Score, want)
	}
}

// Reproduces P5-MEM-02 (P1): partner head must NEVER bypass readAuthoritativeText or leak redacted text.
func TestPhase6L1_P5Mem02_PartnerHeadUsesAuthoritativeRead(t *testing.T) {
	secret := "zqsecret_token_9911"
	longArgs, _ := json.Marshal(map[string]string{"cmd": "deploy --token " + secret + " " + strings.Repeat("--flag x ", 80)})
	shortArgs, _ := json.Marshal(map[string]string{"cmd": "deploy --token " + secret})
	for _, tc := range []struct {
		name string
		args json.RawMessage
	}{{"long_call_cached_head", longArgs}, {"short_call_reader_refuses", shortArgs}} {
		s := &corpus.Session{
			ID: "red",
			Msgs: []protocol.Message{
				{Role: "user", Content: "deploy"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: tc.args}}},
				{Role: "tool", ToolCallID: "c1", Name: "bash", Content: "zqdeployfail: connection refused"},
			},
			Seqs: []int64{1, 2, 3},
		}
		reader := func(sid string, seq int64, ordinal int, callID string, kind sessionlog.Kind) (string, bool) {
			if kind == sessionlog.KindCall {
				if tc.name == "long_call_cached_head" {
					return "bash cmd: deploy --token [REDACTED]", true
				}
				return "", false
			}
			if kind == sessionlog.KindResult {
				return "zqdeployfail: connection refused", true
			}
			return "", false
		}
		idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 8, SourceReader: reader}, []*corpus.Session{s}, nil, nil, 1)
		res, _ := idx.Navigate(context.Background(), "zqdeployfail", nil)
		if len(res.Raw) == 0 {
			t.Fatalf("%s: fixture failed", tc.name)
		}
		if strings.Contains(res.Raw[0].PartnerText, secret) {
			t.Errorf("P5-MEM-02 (%s): partner head leaked redacted/refused secret: %q", tc.name, res.Raw[0].PartnerText)
		}
	}
}

// Reproduces P5-MEM-03: readAuthoritativeText must match by Ordinal when duplicate call IDs share a row.
func TestPhase6L1_P5Mem03_AuthoritativeReadRespectsOrdinal(t *testing.T) {
	call := func(cmd string) protocol.ToolCall {
		return protocol.ToolCall{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"` + cmd + `"}`)}
	}
	dup := &corpus.Session{
		ID: "dup",
		Msgs: []protocol.Message{
			{Role: "user", Content: "build"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{call("make zqbeta"), call("make zqalpha")}},
		},
		Seqs: []int64{1, 2},
	}
	idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 10}, []*corpus.Session{dup}, nil, nil, 1)
	res, err := idx.Navigate(context.Background(), "zqalpha", nil)
	if err != nil || len(res.Raw) != 1 {
		t.Fatalf("fixture: err=%v raw=%d", err, len(res.Raw))
	}
	if res.Raw[0].ExactLocator != "dup#2@2[c1]" || !strings.Contains(res.Raw[0].ShownText, "zqalpha") {
		t.Errorf("P5-MEM-03: readAuthoritativeText served sibling call: loc=%s shown=%q", res.Raw[0].ExactLocator, res.Raw[0].ShownText)
	}
}

// Reproduces P5-MEM-05: multi-fragment OmittedBytes excludes separator bytes & FragmentCount ignores
// separator strings embedded in source text.
func TestPhase6L1_P5Mem05_MultiFragmentExactBytesAndCount(t *testing.T) {
	const sep = "\n...\n"
	text := strings.Repeat("filler line\n", 300) + "RARE_A_7711\n" +
		strings.Repeat("filler line\n", 600) + "RARE_B_8822\n" +
		strings.Repeat("filler line\n", 600) + "RARE_C_9933\n" +
		strings.Repeat("filler line\n", 300)
	shown, _, omitted, _ := ProjectBoundedRead(text, []string{"rare_a_7711", "rare_b_8822", "rare_c_9933"}, DefaultBoundedReadBytes, true)
	frags := strings.Split(shown, sep)
	srcBytes := 0
	for _, f := range frags {
		srcBytes += len(f)
	}
	if omitted != len(text)-srcBytes {
		t.Errorf("P5-MEM-05: OmittedBytes=%d counted separator bytes; true omitted=%d (len=%d srcShown=%d)",
			omitted, len(text)-srcBytes, len(text), srcBytes)
	}
	if len(shown) > DefaultBoundedReadBytes || !utf8.ValidString(shown) {
		t.Errorf("budget or UTF-8 violated: len=%d", len(shown))
	}

	// Source text containing "\n...\n" must NOT inflate FragmentCount!
	advText := strings.Repeat("x\n...\ny\n", 200) + "zqadv_needle\n" + strings.Repeat("z\n", 100)
	s := p6ToolSession("adv", "adv", "c1", `{"cmd":"cat"}`, advText)
	idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{s}, nil, nil, 1)
	res, _ := idx.Navigate(context.Background(), "zqadv_needle", nil)
	if len(res.Raw) == 0 {
		t.Fatal("fixture failed")
	}
	if res.Raw[0].FragmentCount != 1 {
		t.Errorf("P5-MEM-05: FragmentCount=%d fooled by literal separator in source text (want 1)", res.Raw[0].FragmentCount)
	}
}

// Reproduces P5-MEM-06: PageReadLimitBytes <= 512 must still bound len(ShownText) + len(PartnerText).
func TestPhase6L1_P5Mem06_SmallBudgetIncludesPartner(t *testing.T) {
	longArgs, _ := json.Marshal(map[string]string{"cmd": "build " + strings.Repeat("--flag x ", 100)})
	body := strings.Repeat("log line ok\n", 1000) + "zqfail marker\n" + strings.Repeat("tail\n", 400)
	for _, limit := range []int{4096, 512, 300} {
		s := p6ToolSession("b", "build", "c1", string(longArgs), body)
		idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 8, PageReadLimitBytes: limit}, []*corpus.Session{s}, nil, nil, 1)
		res, _ := idx.Navigate(context.Background(), "zqfail", nil)
		if len(res.Raw) == 0 {
			t.Fatal("fixture failed")
		}
		tot := len(res.Raw[0].ShownText) + len(res.Raw[0].PartnerText)
		if tot > limit {
			t.Errorf("P5-MEM-06 limit=%d: total %dB (body=%d + partner=%d) exceeds limit",
				limit, tot, len(res.Raw[0].ShownText), len(res.Raw[0].PartnerText))
		}
	}
}

// Reproduces P5-MEM-07: nested execution-context keys (timeout/mode inside arrays/objects) must NOT crowd out cmd.
func TestPhase6L1_P5Mem07_NestedExecKeysDoNotCrowdCommand(t *testing.T) {
	var jobs []map[string]any
	for i := range 40 {
		jobs = append(jobs, map[string]any{"name": fmt.Sprintf("j%02d", i), "timeout": 30, "mode": "parallel"})
	}
	cmd := "cat > /app/run.sh <<'EOF'\n" + strings.Repeat("echo step; ", 80) + "\nEOF\nbash /app/zqrunner.sh"
	args, _ := json.Marshal(map[string]any{"cmd": cmd, "timeout_sec": 60, "jobs": jobs})
	s := p6ToolSession("hd", "run", "c1", string(args), "zqheredoc: syntax error")
	idx := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{s}, nil, nil, 1)
	res, _ := idx.Navigate(context.Background(), "zqheredoc", nil)
	if len(res.Raw) == 0 {
		t.Fatal("fixture failed")
	}
	if !strings.Contains(res.Raw[0].PartnerText, "cmd: cat > /app/run.sh") {
		t.Errorf("P5-MEM-07: nested timeout/mode crowded out cmd in partner head: %q", res.Raw[0].PartnerText)
	}
	if !strings.Contains(res.Raw[0].PartnerText, "timeout_sec: 60") {
		t.Errorf("top-level timeout_sec should still be preserved: %q", res.Raw[0].PartnerText)
	}
}
