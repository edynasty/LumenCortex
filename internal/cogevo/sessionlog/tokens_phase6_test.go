package sessionlog

import (
	"encoding/json"
	"strings"
	"testing"
)

// Restores Opus regression test (P5-MEM-04): StreamSpans offsets must slice the original text
// verbatim (case-folded), including for plural->singular tokens with multi-byte Unicode runes.
func TestPhase6_P5Mem04_StreamSpansAreOffsetsIntoOriginalText(t *testing.T) {
	samples := []string{
		"B7ǅΣS errors modules KelvinTests foo_bar/baz.go deadbeef1234",
		"Workers failed with 42 timeouts on /app/src/handler.go commit a1b2c3d4e5",
		"中文测试函数 CamelCaseItems classes",
	}
	for _, text := range samples {
		StreamSpans(text, TokensCode, func(tok string, start, end int) {
			if start < 0 || end > len(text) || start >= end {
				t.Errorf("invalid span [%d,%d) for tok=%q in %q", start, end, tok, text)
				return
			}
			slice := text[start:end]
			if strings.HasPrefix(tok, "#h:") {
				want := strings.TrimPrefix(tok, "#h:")
				if strings.ToLower(slice) != want {
					t.Errorf("hex span mismatch: tok=%q slice=%q (lower=%q) in %q", tok, slice, strings.ToLower(slice), text)
				}
				return
			}
			if strings.ToLower(slice) != tok {
				t.Errorf("P5-MEM-04 span mismatch: tok=%q slice=%q (lower=%q) span=[%d,%d) in %q",
					tok, slice, strings.ToLower(slice), start, end, text)
			}
		})
	}
}

// Restores Opus regression test (P5-MEM-04): ArgsLines must match ArgsText lines with exact keys.
func TestPhase6_P5Mem04_ArgsLinesMatchArgsTextWithKeys(t *testing.T) {
	raw := json.RawMessage(`{"cmd":"go test ./...","timeout_sec":30,"nested":{"mode":"fast","items":["a","b"]}}`)
	var keys, lines []string
	if !ArgsLines(raw, func(k, l string) {
		keys = append(keys, k)
		lines = append(lines, l)
	}) {
		t.Fatal("ArgsLines returned false for valid JSON")
	}
	wantText := ArgsText(raw)
	gotText := strings.Join(lines, "\n")
	if gotText != wantText {
		t.Fatalf("ArgsLines joined != ArgsText:\ngot:  %q\nwant: %q", gotText, wantText)
	}
	if len(keys) != 5 {
		t.Fatalf("expected 5 scalar lines, got %d (%v)", len(keys), keys)
	}
}
