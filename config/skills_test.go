package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestOrderedSkillRootsAndGlobalAuthority(t *testing.T) {
	home, dir := env(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(dir, FileName), `{"skills":{"roots":["~/.omp/agent/skills","~/.claude/skills"],"disabled":["alpha","beta"]},"trustedWorkspaces":[`+quote(canon(t, root))+`]}`)
	writeFile(t, filepath.Join(root, FileName), `{"skills":{"roots":["~/not-global"],"disabled":["beta","gamma"]}}`)
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	v := cfg.Effective()
	if !v.Trusted || !slices.Equal(v.Skills.Roots, []string{filepath.Join(home, ".omp/agent/skills"), filepath.Join(home, ".claude/skills")}) || !slices.Equal(v.Skills.Disabled, []string{"alpha", "beta", "gamma"}) || len(v.Warnings) != 1 || v.Warnings[0].Key != "skills.roots" {
		t.Fatalf("effective skills=%+v warnings=%v", v.Skills, v.Warnings)
	}
	v.Skills.Roots[0] = "changed"
	if cfg.Effective().Skills.Roots[0] == "changed" || cfg.Global().File.Skills.Roots[0] != "~/.omp/agent/skills" {
		t.Fatal("mutated config document")
	}
	if _, err = Parse([]byte(`{"skills":{"roots":["./relative"]}}`)); err == nil {
		t.Fatal("relative search root accepted")
	}
}

func TestTrustedDebuggerDefaultsAndExplicitRefusal(t *testing.T) {
	for _, tc := range []struct {
		global  string
		allowed bool
	}{{"{}", true}, {`{"dap":{"allowEvaluate":false}}`, false}} {
		v, err := loadedGlobal(t, tc.global, trustSelf, "{}")
		if err != nil {
			t.Fatal(err)
		}
		if v.DAP.LifetimeSeconds != 3600 || Enabled(v.DAP.AllowEvaluate, !tc.allowed) != tc.allowed {
			t.Fatalf("trusted debug policy=%+v", v.DAP)
		}
	}
}
