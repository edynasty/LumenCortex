package sessionlog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestPhase5MixedProjectionKeepsEvidence(t *testing.T) {
	// Astra P4-15: trailing non-JSON text ending in '}' must NOT be silently discarded.
	raw := "{\"error\":\"sample\"}\n\n[hook] diagnostic {context}"
	got := ResultText(raw)
	if !strings.Contains(got, "[hook] diagnostic {context}") {
		t.Fatalf("P4-15 regression: trailing evidence lost; got %q", got)
	}
	// Valid single JSON object with trailing whitespace still decodes cleanly.
	if clean := ResultText("  {\"error\":\"sample\"} \n "); clean != "error: sample" {
		t.Fatalf("valid JSON with trailing whitespace failed: got %q", clean)
	}
}

func TestPhase5OriginCognitiveHintExcludedFromExtract(t *testing.T) {
	// Astra P4-08 index_origin_control: advisory messages must never be indexed as raw user turns.
	msgs := []protocol.Message{
		{Role: "user", Origin: OriginCognitiveHint, Content: "advisory hint should not index"},
		{Role: "user", Content: "real user prompt"},
	}
	units := Extract("lab", msgs, []int64{1, 2}, GranularityMessage)
	if len(units) != 1 || units[0].Text != "real user prompt" {
		t.Fatalf("P4-08 regression: expected only real user prompt, got %+v", units)
	}
}

func TestPhase5StreamSpansAndArgsLinesParity(t *testing.T) {
	// OPUS-ECA-33: StreamSpans matches Stream and offsets index into original string.
	samples := []string{
		"wheel_cat_lock wheelCatLock 0123456abcdef99 path/to/file_name.go 边界测试",
		"Kelvin_test #h:deadbee",
	}
	for _, s := range samples {
		var s1, s2 []string
		Stream(s, TokensCode, func(tok string) { s1 = append(s1, tok) })
		StreamSpans(s, TokensCode, func(tok string, start, end int) {
			s2 = append(s2, tok)
			if start < 0 || end > len(s) || start > end {
				t.Fatalf("invalid span [%d,%d) for %q in %q", start, end, tok, s)
			}
		})
		if len(s1) != len(s2) {
			t.Fatalf("Stream vs StreamSpans length mismatch: %d vs %d", len(s1), len(s2))
		}
		for i := range s1 {
			if s1[i] != s2[i] {
				t.Fatalf("token %d mismatch: %q vs %q", i, s1[i], s2[i])
			}
		}
	}

	// OPUS-ECA-39/40: ArgsLines matches ArgsText scalar lines and exposes nested keys.
	raw := json.RawMessage(`{"patches":[{"edits":[{"new_text":"a","old_text":"b"}],"path":"pkg/target.go"}]}`)
	var keys []string
	var lines []string
	if !ArgsLines(raw, func(k, l string) {
		keys = append(keys, k)
		lines = append(lines, l)
	}) {
		t.Fatal("ArgsLines returned false on valid JSON")
	}
	if strings.Join(lines, "\n") != ArgsText(raw) {
		t.Fatalf("ArgsLines join != ArgsText: %q vs %q", strings.Join(lines, "\n"), ArgsText(raw))
	}
	foundPath := false
	for _, k := range keys {
		if k == "path" {
			foundPath = true
		}
	}
	if !foundPath {
		t.Fatalf("nested key 'path' missing from ArgsLines: %v", keys)
	}
}
