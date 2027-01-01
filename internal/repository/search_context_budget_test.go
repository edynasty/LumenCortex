package repository

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const contextEnvelopeBytes = len(`{"matches":[],"truncated":false,"engine":"go"}`)

func TestSearchContextWireBudgetEdges(t *testing.T) {
	root := t.TempDir()
	const before = "<before>&\"\t"
	const match = "αneedle🙂"
	const afterInvalid = "caf\xe9"
	const afterEscaped = "after\t<>&\""
	data := before + "\r\n\r\n" + match + "\r\n" + afterInvalid + "\r\n" + afterEscaped + "\n"
	if err := os.WriteFile(filepath.Join(root, "context.txt"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	service, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	want := ToolSearchMatch{
		SearchMatch: SearchMatch{Path: "context.txt", Line: 3, Column: 3, Text: match},
		Before:      []string{before, ""},
		After:       []string{afterInvalid, afterEscaped},
	}
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	exact := contextEnvelopeBytes + len(encoded) + 1
	rawLowerBound := contextEnvelopeBytes + len(before) + len(match) + len(afterInvalid) + len(afterEscaped) + 1
	if rawLowerBound >= exact {
		t.Fatal("fixture must distinguish raw and JSON wire cost")
	}
	for _, tc := range []struct {
		budget int
		fits   bool
	}{{exact - 1, false}, {exact, true}, {exact + 1, true}, {rawLowerBound, false}, {rawLowerBound - 1, false}, {rawLowerBound - 2, false}} {
		got, err := service.WithSearchLimits(nil, tc.budget).SearchTextWithOptions(t.Context(), "needle", ".", 10, SearchOptions{Context: 2})
		if err != nil {
			t.Fatal(err)
		}
		if got.Engine != "go" || got.Matches == nil || got.Truncated == tc.fits {
			t.Fatalf("budget=%d fits=%t: %+v", tc.budget, tc.fits, got)
		}
		if tc.fits {
			if len(got.Matches) != 1 || !reflect.DeepEqual(got.Matches[0], want) {
				t.Fatalf("budget=%d: %+v want %+v", tc.budget, got.Matches, want)
			}
		} else if len(got.Matches) != 0 {
			t.Fatalf("budget=%d admitted oversized row", tc.budget)
		}
	}
}

func TestSearchContextOverBudgetPreservesPriorRows(t *testing.T) {
	huge := strings.Repeat("q", 200<<10)
	for _, tc := range []struct{ name, text string }{
		{"before", huge + "\nneedle-b\n"},
		{"after", "needle-b\n" + huge + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("intro\r\nneedle-a\r\nend\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "z.txt"), []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			s, err := New(root)
			if err != nil {
				t.Fatal(err)
			}
			want := ToolSearchMatch{SearchMatch: SearchMatch{Path: "a.txt", Line: 2, Column: 1, Text: "needle-a"}, Before: []string{"intro"}, After: []string{"end"}}
			row, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			budget := contextEnvelopeBytes + len(row) + 1 + 128
			got, err := s.WithSearchLimits(nil, budget).SearchTextWithOptions(t.Context(), "needle", ".", 10, SearchOptions{Context: 1})
			if err != nil || !got.Truncated || len(got.Matches) != 1 || !reflect.DeepEqual(got.Matches[0], want) {
				t.Fatalf("prior completed row: %+v %v", got, err)
			}
		})
	}
}

func BenchmarkSearchContextBudget(b *testing.B) {
	for _, tc := range []struct {
		name, body string
		fits       bool
	}{
		{"fits", "before\nneedle\nafter\n", true},
		{"oversized", "needle\n" + strings.Repeat("x", 512<<10) + "\n", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			root := b.TempDir()
			if err := os.WriteFile(filepath.Join(root, "context.txt"), []byte(tc.body), 0o600); err != nil {
				b.Fatal(err)
			}
			service, err := New(root)
			if err != nil {
				b.Fatal(err)
			}
			service = service.WithSearchLimits(nil, 4<<10)
			b.ReportAllocs()
			for b.Loop() {
				got, err := service.SearchTextWithOptions(b.Context(), "needle", ".", 10, SearchOptions{Context: 1})
				if err != nil || got.Truncated == tc.fits || len(got.Matches) != lenForFit(tc.fits) {
					b.Fatalf("result %+v %v", got, err)
				}
			}
		})
	}
}
func lenForFit(fits bool) int {
	if fits {
		return 1
	}
	return 0
}
