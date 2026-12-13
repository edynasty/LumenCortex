package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestR3NativeAgentDirectories(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)
	if h, err := os.UserHomeDir(); err != nil || h != profile || !filepath.IsAbs(profile) {
		t.Fatal("unexpected private user profile")
	}
	override := filepath.Join(profile, "separate", "agent")
	fallback := filepath.Join(profile, ".omp", "agent")
	for i, x := range []struct{ raw, dir string }{{" " + override + string(filepath.Separator) + ". ", override}, {"relative", fallback}, {" \t ", fallback}} {
		t.Setenv("PI_CODING_AGENT_DIR", x.raw)
		dir, err := OMPAgentDir()
		if err != nil || dir != x.dir || OMPConfigPath() != filepath.Join(x.dir, "config.yml") {
			t.Fatalf("case %d: native resolution or settings path", i)
		}
	}
}
