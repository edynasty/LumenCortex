package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/skills"
)

func TestWP8StorageHealthDoesNotApplyChangedConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	workspace := t.TempDir()
	e, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	applied := e.resources.MaxAgents()
	next := "2"
	if applied == 2 {
		next = "3"
	}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	contents := `{"concurrency":{"maxAgents":` + next + `}}`
	if err = os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(workspace)
	if err != nil || cfg.Effective().Concurrency.MaxAgents == applied {
		t.Fatalf("control config was not changed: %v", err)
	}
	got := e.StorageHealthSnapshot()
	if got.DatabaseKind != "workspace_store" || got.Budget.MaxAgents != applied || e.resources.MaxAgents() != applied {
		t.Fatalf("applied resources changed: %+v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != contents {
		t.Fatalf("config changed on read: %v", err)
	}
}

func TestWP8StorageSkillsSameReadSourceAndContentIdentity(t *testing.T) {
	own, other := t.TempDir(), t.TempDir()
	reg, err := skills.NewRegistry(nil, []skills.Root{
		{Path: own, Source: skills.SourceLumenCortex, Writable: true},
		{Path: other, Source: skills.SourceAgents},
	})
	if err != nil {
		t.Fatal(err)
	}
	write := func(dir, id, value string) {
		t.Helper()
		p := filepath.Join(dir, id)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "SKILL.md"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(own, "same", "# preferred\n")
	write(other, "same", "# different\n")
	write(own, "oversized", strings.Repeat("x", skills.MaxSkillBytes+1))
	catalog, err := reg.InspectWP8(skills.ScopeProject)
	if err != nil || len(catalog.Entries) != 3 {
		t.Fatalf("inspect: %+v, %v", catalog.Entries, err)
	}
	if _, _, ok := catalog.ReadWP8Source(skills.ScopeProject, skills.SourceAgents, "same"); ok {
		t.Fatal("shadowed source resolved")
	}
	if _, _, ok := catalog.ReadWP8Source(skills.ScopeProject, skills.SourceLumenCortex, "oversized"); ok {
		t.Fatal("over-limit source resolved")
	}
	row, body, ok := catalog.ReadWP8Source(skills.ScopeProject, skills.SourceLumenCortex, "same")
	if !ok || body != "# preferred\n" || row.Revision == "" {
		t.Fatal("preferred source missing")
	}
	write(own, "same", "# replaced\n")
	_, snapshotBody, ok := catalog.ReadWP8Source(skills.ScopeProject, skills.SourceLumenCortex, "same")
	if !ok || snapshotBody != body {
		t.Fatal("same-read snapshot moved")
	}
	fresh, err := reg.InspectWP8(skills.ScopeProject)
	if err != nil || fresh.Cut == catalog.Cut {
		t.Fatal("replaced bytes did not change basis")
	}
}
