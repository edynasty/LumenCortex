package main

import (
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// R2: the labeller sees a shell result's output, not the command it echoes; other results are unchanged.
func TestWithoutEcho(t *testing.T) {
	got := sessionlog.ResultText(withoutEcho(`{"cancelled":false,"command":"cat results.json","exitCode":0,"stdout":{"head":"G 1580.52"}}`))
	if strings.Contains(got, "cat results.json") || !strings.Contains(got, "G 1580.52") || !strings.Contains(got, "exitCode: 0") {
		t.Fatalf("got %q", got)
	}
	for _, s := range []string{"plain output", `{"bytes":12,"path":"a.py"}`, `{"note":{"id":"n1"}}`} {
		if withoutEcho(s) != s {
			t.Fatalf("changed %q", s)
		}
	}
}
