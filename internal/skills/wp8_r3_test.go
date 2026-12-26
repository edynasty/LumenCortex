package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestWP8R303SkillSymlinkContainment(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "skills")
	outside := filepath.Join(tmp, "outside.txt")
	secret := "OUTSIDE_SKILL_SENTINEL"
	if err := os.WriteFile(outside, []byte("---\ndescription: "+secret+"\n---\n"+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Ordinary skill: metadata, body and byte size remain available.
	writeSkill(t, filepath.Join(root, "ordinary"), "---\ndescription: ordinary description\n---\nordinary body\n")

	// A SKILL.md symlink escaping its skill directory must not disclose target bytes.
	if err := os.MkdirAll(filepath.Join(root, "escaped-file"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escaped-file", "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	// A safe skill-directory symlink whose target remains inside the root is readable.
	realDir := filepath.Join(root, "real-target")
	writeSkill(t, realDir, "---\ndescription: linked safe\n---\nlinked body\n")
	if err := os.Symlink(realDir, filepath.Join(root, "linked-safe")); err != nil {
		t.Fatal(err)
	}

	// A skill-directory symlink escaping the configured root is not readable.
	externalDir := filepath.Join(tmp, "external-skill")
	writeSkill(t, externalDir, "---\ndescription: "+secret+" dir\n---\n"+secret+" dir body\n")
	if err := os.Symlink(externalDir, filepath.Join(root, "escaped-dir")); err != nil {
		t.Fatal(err)
	}

	r, err := NewRegistry(nil, []Root{{Source: SourceLumenCortex, Path: root, Writable: true}})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := r.InspectWP8(ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]WP8CatalogEntry{}
	for _, entry := range cat.Entries {
		byID[entry.ID] = entry
		if strings.Contains(entry.Description, secret) || strings.Contains(entry.content, secret) {
			t.Fatalf("escaped skill disclosed outside content: %+v", entry.Skill)
		}
	}
	if got := byID["ordinary"]; got.Description != "ordinary description" || got.content != "---\ndescription: ordinary description\n---\nordinary body\n" || got.Bytes != int64(len(got.content)) {
		t.Fatalf("ordinary metadata/body/size wrong: %+v content=%q", got.Skill, got.content)
	}
	if got := byID["linked-safe"]; got.Error != "" || got.Description != "linked safe" || !strings.Contains(got.content, "linked body") {
		t.Fatalf("safe linked skill rejected: %+v err=%q", got.Skill, got.Error)
	}
	for _, id := range []string{"escaped-file", "escaped-dir"} {
		got := byID[id]
		if got.Error == "" || got.content != "" || got.Bytes != 0 || got.Description != "" {
			t.Fatalf("%s leaked or was accepted: %+v content=%q bytes=%d", id, got.Skill, got.content, got.Bytes)
		}
		if _, body, ok := cat.ReadWP8Source(ScopeProject, SourceLumenCortex, id); ok || body != "" {
			t.Fatalf("%s content readable after escape: ok=%v body=%q", id, ok, body)
		}
	}
}

func TestWP8RejectsRedirectedOMPAgent(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	writeSkill(t, filepath.Join(outside, "skills", "outside"), "private body")
	agent := filepath.Join(home, "custom-agent")
	if err := os.Symlink(outside, agent); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	r, err := NewRegistry(DefaultRoots("", home, ""))
	if err != nil {
		t.Fatal(err)
	}
	r = r.WithConfig(config.Skills{Roots: []string{filepath.Join(agent, "skills")}})
	cat, err := r.InspectWP8(ScopeGlobal)
	if err != nil || !cat.Incomplete || len(cat.Entries) != 0 {
		t.Fatalf("redirected OMP agent: %+v, %v", cat, err)
	}
}

func TestWP8R303SkillsRootEscapeRejected(t *testing.T) {
	tmp := t.TempDir()
	workspace := filepath.Join(tmp, "ws")
	external := filepath.Join(tmp, "external-root")
	writeSkill(t, filepath.Join(external, "outside"), "---\ndescription: root escape sentinel\n---\nbody\n")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(workspace, ".lumencortex", "skills")
	if err := os.MkdirAll(filepath.Dir(alias), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, alias); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistry(nil, []Root{{Source: SourceLumenCortex, Path: alias, Writable: true}})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := r.InspectWP8(ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range cat.Entries {
		if entry.ID == "outside" && entry.Error == "" {
			t.Fatalf("symlinked skills root outside authority was read: %+v", entry.Skill)
		}
	}
}
