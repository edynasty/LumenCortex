package config

import (
	"path/filepath"
	"testing"
)

func TestSubagentMaxWorkspaceMayOnlyNarrowGlobal(t *testing.T) {
	_, global := env(t)
	writeFile(t, filepath.Join(global, FileName), `{"effort":{"subagentMax":"medium"}}`)
	for _, tc := range []struct {
		workspace string
		want      Effort
	}{
		{`{"effort":{"default":"auto"}}`, EffortMedium},
		{`{"effort":{"subagentMax":"max"}}`, EffortMedium},
		{`{"effort":{"subagentMax":"low"}}`, EffortLow},
	} {
		ws := t.TempDir()
		writeFile(t, filepath.Join(ws, FileName), tc.workspace)
		cfg, err := Load(ws)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Effective().SubagentMax; got != tc.want {
			t.Fatalf("workspace %s: got %q, want %q", tc.workspace, got, tc.want)
		}
	}
}
