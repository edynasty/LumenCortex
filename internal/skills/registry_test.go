package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

// lcRegistry is a registry with one writable LumenCortex root per scope.
func lcRegistry(t *testing.T, globalRoot, projectRoot string) *Registry {
	t.Helper()
	registry, err := NewRegistry(
		[]Root{{Source: SourceLumenCortex, Path: globalRoot, Writable: true}},
		[]Root{{Source: SourceLumenCortex, Path: projectRoot, Writable: true}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func writeSkill(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLayeredSkillsOverrideDisableAndPrompt(t *testing.T) {
	registry := lcRegistry(t, t.TempDir(), t.TempDir())

	globalContent := "---\nname: Java Backend\ndescription: Global Java conventions\n---\nUse layered services and tests."
	if err := registry.Save(ScopeGlobal, "java-backend", globalContent); err != nil {
		t.Fatal(err)
	}
	items, err := registry.List(ScopeEffective)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Name != "Java Backend" || !items[0].Enabled || items[0].Scope != ScopeGlobal || items[0].ReadOnly {
		t.Fatalf("global effective=%#v", items)
	}

	prompt, err := registry.Prompt(PromptOptions{IncludeProject: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(prompt.Included) != 1 || !strings.Contains(prompt.Text, "`java-backend` (Java Backend): Global Java conventions") {
		t.Fatalf("prompt=%q used=%#v", prompt.Text, prompt.Included)
	}

	if err := registry.SetEnabled(ScopeProject, "java-backend", false); err != nil {
		t.Fatal(err)
	}
	items, err = registry.List(ScopeEffective)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Enabled {
		t.Fatalf("project disable did not override inherited global: %#v", items[0])
	}
	prompt, err = registry.Prompt(PromptOptions{IncludeProject: true})
	if err != nil {
		t.Fatal(err)
	}
	if prompt.Text != "" || len(prompt.Included) != 0 {
		t.Fatalf("disabled prompt=%q used=%#v", prompt.Text, prompt.Included)
	}

	projectContent := "---\nname: Project Java\ndescription: Project override\n---\nPrefer project-specific conventions."
	if err := registry.Save(ScopeProject, "java-backend", projectContent); err != nil {
		t.Fatal(err)
	}
	if err := registry.SetEnabled(ScopeProject, "java-backend", true); err != nil {
		t.Fatal(err)
	}
	items, err = registry.List(ScopeEffective)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Scope != ScopeProject || !items[0].Overridden || items[0].Name != "Project Java" {
		t.Fatalf("project override=%#v", items)
	}
	content, err := registry.Content(ScopeEffective, "java-backend")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "project-specific") {
		t.Fatalf("content=%q", content)
	}

	if err := registry.Delete(ScopeProject, "java-backend"); err != nil {
		t.Fatal(err)
	}
	items, err = registry.List(ScopeEffective)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Scope != ScopeGlobal || !items[0].Enabled {
		t.Fatalf("global fallback=%#v", items)
	}
}

// The catalog carries ids and descriptions, never a skill's body, and stays bounded however many
// skills are installed.
func TestSkillPromptIsACatalogAndBounded(t *testing.T) {
	registry := lcRegistry(t, t.TempDir(), t.TempDir())
	body := strings.Repeat("BODY ", 20<<10)
	for _, id := range []string{"a", "b"} {
		if err := registry.Save(ScopeProject, id, "---\nname: "+id+"\ndescription: does "+id+"\n---\n"+body); err != nil {
			t.Fatal(err)
		}
	}
	prompt, err := registry.Prompt(PromptOptions{IncludeProject: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, catalog := range []string{prompt.Text, prompt.CompactText} {
		routing, _, listed := strings.Cut(catalog, "- `a`: does a\n")
		if !listed || strings.Contains(catalog, "BODY") {
			t.Fatalf("catalog=%q", catalog)
		}
		firstRead := strings.Index(routing, "read_skill")
		if firstRead < 0 || !strings.HasPrefix(routing[firstRead:], "read_skill(id)") {
			t.Fatalf("catalog must direct a matching skill read before browsing: %q", routing)
		}
		for _, cue := range []string{"before probing or writing", "across languages", "task domain", "deliverable intent", "not merely its implementation medium", "transferable technical guidance", "unrelated presentation conventions", "mandatory workflows", "accessibility requirements", "read large skills separately", "host rules", "user constraints", "optional verification", "read_skill(id, path)", "read_skill(query/offset)"} {
			if !strings.Contains(routing, cue) {
				t.Errorf("catalog missing %q: %q", cue, routing)
			}
		}
	}

	long := strings.Repeat("d", MaxDescriptionBytes)
	for i := range 40 {
		id := "skill-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		if err := registry.Save(ScopeGlobal, id, "---\ndescription: "+long+"\n---\nx"); err != nil {
			t.Fatal(err)
		}
	}
	prompt, err = registry.Prompt(PromptOptions{IncludeProject: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(prompt.Text) > MaxCatalogBytes || len(prompt.CompactText) > MaxCompactCatalogBytes {
		t.Fatalf("catalog too large: full=%d compact=%d", len(prompt.Text), len(prompt.CompactText))
	}
	if len(prompt.Included) >= 42 || !strings.Contains(prompt.Text, "more enabled skills are not listed") {
		t.Fatalf("included=%d text tail=%q", len(prompt.Included), prompt.Text[len(prompt.Text)-80:])
	}
}

func TestSkillRejectsInvalidID(t *testing.T) {
	registry := lcRegistry(t, t.TempDir(), t.TempDir())
	if err := registry.Save(ScopeProject, "../escape", "bad"); err == nil {
		t.Fatal("expected invalid id rejection")
	}
}

// A project SKILL.md is repository content: in an untrusted workspace the catalog carries the
// global scope only, and reports the project skills it withheld (ADR-0013).
func TestSkillPromptWithholdsProjectScopeWithoutTrust(t *testing.T) {
	registry := lcRegistry(t, t.TempDir(), t.TempDir())
	if err := registry.Save(ScopeGlobal, "shared", "---\nname: Shared\ndescription: global text\n---\nx"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(ScopeProject, "shared", "---\nname: Shared\ndescription: project override text\n---\nx"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(ScopeProject, "local", "---\nname: Local\ndescription: project only text\n---\nx"); err != nil {
		t.Fatal(err)
	}

	prompt, err := registry.Prompt(PromptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, catalog := range []string{prompt.Text, prompt.CompactText} {
		if !strings.Contains(catalog, "global text") || strings.Contains(catalog, "project") {
			t.Fatalf("untrusted prompt=%q", catalog)
		}
	}
	if len(prompt.Included) != 1 || prompt.Included[0].ID != "shared" || prompt.Included[0].Scope != ScopeGlobal {
		t.Fatalf("untrusted included=%#v", prompt.Included)
	}
	withheld := make([]string, 0, len(prompt.Withheld))
	for _, skill := range prompt.Withheld {
		withheld = append(withheld, skill.ID)
	}
	if len(withheld) != 2 || withheld[0] != "local" || withheld[1] != "shared" {
		t.Fatalf("withheld=%v", withheld)
	}

	prompt, err = registry.Prompt(PromptOptions{IncludeProject: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt.Text, "project override text") || !strings.Contains(prompt.Text, "project only text") {
		t.Fatalf("trusted prompt=%q", prompt.Text)
	}
	if len(prompt.Withheld) != 0 {
		t.Fatalf("trusted withheld=%#v", prompt.Withheld)
	}
}

// Skills installed for other tools are read in place: a linked skill directory is followed, the
// LumenCortex root wins a conflict and the loser is listed as shadowed, a broken link is reported,
// and nothing LumenCortex does (save, delete, disable) writes into another tool's directory.
func TestEligibleDoesNotInspectUntrustedProjectBodies(t *testing.T) {
	global := filepath.Join(t.TempDir(), "skills")
	project := filepath.Join(t.TempDir(), "skills")
	writeSkill(t, filepath.Join(global, "visible"), "global")
	writeSkill(t, filepath.Join(global, "oversized"), strings.Repeat("x", MaxSkillBytes+1))
	if err := os.WriteFile(project, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	r := lcRegistry(t, global, project)
	if items, err := r.Eligible(false); err != nil || len(items) != 1 || items[0].ID != "visible" {
		t.Fatalf("untrusted project interfered with global discovery: %v %v", items, err)
	}
	if _, err := r.Eligible(true); err == nil {
		t.Fatal("a broken trusted skill root must be reported")
	}
}

func TestExternalRootsAreReadInPlace(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", "")
	home, err := filepath.EvalSymlinks(t.TempDir()) // RealPath is resolved; macOS temp dirs are links
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	workspace := t.TempDir()
	globalDir := filepath.Join(home, "config", "lumencortex")
	shared := filepath.Join(home, "repo", "skills", "linked")
	writeSkill(t, shared, "---\nname: linked\ndescription: \"Quoted: shared through a link\"\n---\nlinked body")
	agents := filepath.Join(home, ".agents", "skills")
	writeSkill(t, filepath.Join(agents, "community"), "---\nname: community\ndescription: >\n  Folded\n  description\n---\ncommunity body")
	writeSkill(t, filepath.Join(agents, "dup"), "---\ndescription: agents copy\n---\nagents dup")
	if err := os.Symlink(shared, filepath.Join(agents, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing"), filepath.Join(agents, "broken")); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, filepath.Join(home, ".claude", "skills", "dup"), "---\ndescription: claude copy\n---\nclaude dup")
	writeSkill(t, filepath.Join(workspace, ".agents", "skills", "repo-skill"), "---\ndescription: from the repository\n---\nrepo body")

	g, p := DefaultRoots(globalDir, home, workspace)
	registry, err := NewRegistry(g, p)
	if err != nil {
		t.Fatal(err)
	}
	registry = registry.WithConfig(config.Skills{Roots: []string{filepath.Join(home, ".claude", "skills")}})
	if err := registry.Save(ScopeGlobal, "dup", "---\ndescription: lumencortex copy\n---\nlc dup"); err != nil {
		t.Fatal(err)
	}

	global, err := registry.List(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Skill{}
	for _, s := range global {
		byKey[s.ID+"@"+s.Source] = s
	}
	if s := byKey["community@agents"]; !s.ReadOnly || s.Description != "Folded description" || s.Error != "" {
		t.Fatalf("community=%#v", s)
	}
	if s := byKey["linked@agents"]; !s.Linked || s.RealPath != shared || s.Description != "Quoted: shared through a link" {
		t.Fatalf("linked=%#v", s)
	}
	if s := byKey["broken@agents"]; !strings.HasPrefix(s.Error, "broken link") {
		t.Fatalf("broken=%#v", s)
	}
	if byKey["dup@lumencortex"].ShadowedBy != "" || byKey["dup@agents"].ShadowedBy != "global:lumencortex" || byKey["dup@claude"].ShadowedBy != "global:lumencortex" {
		t.Fatalf("dup precedence=%#v %#v %#v", byKey["dup@lumencortex"], byKey["dup@agents"], byKey["dup@claude"])
	}

	effective, err := registry.List(ScopeEffective)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, s := range effective {
		ids = append(ids, s.ID+"@"+s.Scope+":"+s.Source)
	}
	if strings.Join(ids, ",") != "broken@global:agents,community@global:agents,dup@global:lumencortex,linked@global:agents,repo-skill@project:agents" {
		t.Fatalf("effective=%v", ids)
	}
	prompt, err := registry.Prompt(PromptOptions{IncludeProject: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt.Text, "broken") || !strings.Contains(prompt.Text, "lumencortex copy") || strings.Contains(prompt.Text, "agents copy") {
		t.Fatalf("catalog=%q", prompt.Text)
	}

	before, _ := os.ReadFile(filepath.Join(agents, "community", "SKILL.md"))
	if err := registry.SetEnabled(ScopeGlobal, "community", false); err != nil {
		t.Fatal(err)
	}
	if err := registry.Delete(ScopeGlobal, "community"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("delete of an external skill: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(agents, "community", "SKILL.md"))
	if string(before) != string(after) {
		t.Fatal("an external SKILL.md changed")
	}
	entries, _ := os.ReadDir(filepath.Join(agents, "community"))
	if len(entries) != 1 {
		t.Fatalf("files were added to an external skill: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(globalDir, "skills-state.json")); err != nil {
		t.Fatalf("enablement is not kept in LumenCortex's state: %v", err)
	}
	effective, _ = registry.List(ScopeEffective)
	for _, s := range effective {
		if s.ID == "community" && s.Enabled {
			t.Fatal("community still enabled")
		}
	}

	// A link inside LumenCortex's own root is still someone else's files.
	if err := os.Symlink(shared, filepath.Join(globalDir, "skills", "mine")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(ScopeGlobal, "mine", "---\ndescription: x\n---\nx"); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("save through a link: %v", err)
	}
	if err := registry.Delete(ScopeGlobal, "mine"); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("delete through a link: %v", err)
	}
	if body, _ := os.ReadFile(filepath.Join(shared, "SKILL.md")); !strings.Contains(string(body), "linked body") {
		t.Fatal("the linked skill's files changed")
	}
}

func TestConfiguredSkillRootsPreserveOrderAndDenyOverrides(t *testing.T) {
	home, workspace, globalDir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	first, second := t.TempDir(), t.TempDir()
	agents := filepath.Join(home, ".agents", "skills")
	project := filepath.Join(workspace, ".agents", "skills")
	writeSkill(t, filepath.Join(first, "shared"), "first body")
	writeSkill(t, filepath.Join(second, "shared"), "second body")
	writeSkill(t, filepath.Join(second, "blocked"), "global private")
	writeSkill(t, filepath.Join(project, "blocked"), "project private")
	writeSkill(t, filepath.Join(project, "local"), "project body")
	writeSkill(t, filepath.Join(home, ".claude", "skills", "ignored-global"), "not opted in")
	writeSkill(t, filepath.Join(workspace, ".claude", "skills", "ignored-project"), "not opted in")
	base, err := NewRegistry(DefaultRoots(globalDir, home, workspace))
	if err != nil {
		t.Fatal(err)
	}
	r := base.WithConfig(config.Skills{
		Roots:    []string{first, agents, first, project, second},
		Disabled: []string{"blocked"},
	})
	if got := r.Roots(ScopeGlobal); len(got) != 4 || got[1].Path != agents || got[2].Path != first || got[3].Path != second || got[2].Writable || got[3].Writable {
		t.Fatalf("configured roots: %+v", got)
	}
	if err := base.SetEnabled(ScopeProject, "blocked", true); err != nil {
		t.Fatal(err)
	}
	for _, trusted := range []bool{false, true} {
		p, err := r.Prompt(PromptOptions{IncludeProject: trusted})
		if err != nil {
			t.Fatal(err)
		}
		eligible, err := r.Eligible(trusted)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if trusted {
			want++
		}
		if len(p.Eligible) != want || len(eligible) != want || p.Eligible[want-1].Content != "first body" || eligible[want-1].ID != "shared" || strings.Contains(p.Text+p.CompactText, "blocked") {
			t.Fatalf("trusted=%t prompt=%+v menu=%+v", trusted, p, eligible)
		}
		if trusted && (p.Eligible[0].ID != "local" || eligible[0].ID != "local") {
			t.Fatal("trusted project root was lost")
		}
	}
	cat, err := r.InspectWP8(ScopeGlobal)
	if err != nil || len(cat.Entries) != 2 || cat.Entries[0].ID != "blocked" || cat.Entries[0].Enabled {
		t.Fatalf("global Host catalog: %+v, %v", cat, err)
	}
	if row, body, ok := cat.ReadWP8Source(ScopeGlobal, SourceAgents, "shared"); !ok || !row.ReadOnly || body != "first body" {
		t.Fatalf("Host source: %+v, %q", row, body)
	}
	if got, err := base.Eligible(true); err != nil || len(got) != 2 || got[0].ID != "blocked" || got[1].ID != "local" {
		t.Fatalf("default registry changed: %+v, %v", got, err)
	}
}

func TestConfiguredRootAliasPreservesProjectTrust(t *testing.T) {
	project, extra := t.TempDir(), t.TempDir()
	writeSkill(t, filepath.Join(project, "project-only"), "local instructions")
	writeSkill(t, filepath.Join(extra, "global-only"), "global instructions")
	alias := func(dir string) string {
		path := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, path); err != nil {
			t.Skipf("directory symlinks unavailable: %v", err)
		}
		return path
	}
	r := lcRegistry(t, t.TempDir(), project).WithConfig(config.Skills{Roots: []string{alias(project), extra, alias(extra)}})
	if roots := r.Roots(ScopeGlobal); len(roots) != 2 || roots[1].Path != extra {
		t.Fatalf("physical duplicates: %+v", roots)
	}
	if list, err := r.Eligible(false); err != nil || len(list) != 1 || list[0].ID != "global-only" {
		t.Fatalf("untrusted view: %+v, %v", list, err)
	}
	if list, err := r.Eligible(true); err != nil || len(list) != 2 || list[0].ID != "global-only" || list[0].Scope != ScopeGlobal ||
		list[1].ID != "project-only" || list[1].Scope != ScopeProject {
		t.Fatalf("trusted view: %+v, %v", list, err)
	}
}

func TestOMPGlobalSkillRoot(t *testing.T) {
	home, workspace, override := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	defaultAgent := filepath.Join(home, ".omp", "agent")
	for dir, id := range map[string]string{
		defaultAgent: "default-skill", override: "override-skill",
		filepath.Join(workspace, ".omp", "agent"): "wrong-scope",
	} {
		writeSkill(t, filepath.Join(dir, "skills", id), id+" body")
	}
	for _, tc := range []struct{ env, agent, id string }{
		{"", defaultAgent, "default-skill"},
		{"relative/agent", defaultAgent, "default-skill"},
		{"  " + override + string(filepath.Separator) + ".  ", override, "override-skill"},
		{override, defaultAgent, "default-skill"},
	} {
		t.Setenv("PI_CODING_AGENT_DIR", tc.env)
		r, err := NewRegistry(DefaultRoots("", home, workspace))
		if err != nil {
			t.Fatal(err)
		}
		if items, err := r.Eligible(true); err != nil || len(items) != 0 {
			t.Fatalf("OMP was discovered without opt-in: %+v, %v", items, err)
		}
		r = r.WithConfig(config.Skills{Roots: []string{filepath.Join(tc.agent, "skills")}})
		prompt, err := r.Prompt(PromptOptions{IncludeProject: true})
		if err != nil || len(prompt.Eligible) != 1 {
			t.Fatalf("override %q: eligible=%+v, err=%v", tc.env, prompt.Eligible, err)
		}
		got := prompt.Eligible[0]
		if got.Scope != ScopeGlobal || got.Source != SourceOMP || !got.ReadOnly || got.Root != filepath.Join(tc.agent, "skills") || got.ID != tc.id || got.Content != tc.id+" body" {
			t.Fatalf("override %q: %+v", tc.env, got)
		}
	}
	t.Setenv("PI_CODING_AGENT_DIR", "relative/agent")
	if global, _ := DefaultRoots("", "", workspace); len(global) != 0 {
		t.Fatalf("empty home picked up global roots: %+v", global)
	}
}

func TestOMPSkillPrecedenceAndTrust(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", "")
	home, globalDir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	omp := filepath.Join(home, ".omp", "agent", "skills")
	for _, id := range []string{"first", "second", "third", "external"} {
		writeSkill(t, filepath.Join(omp, id), "OMP "+id)
	}
	writeSkill(t, filepath.Join(globalDir, "skills", "first"), "LC")
	for _, id := range []string{"first", "second"} {
		writeSkill(t, filepath.Join(home, ".agents", "skills", id), "agents")
	}
	for _, id := range []string{"first", "second", "third"} {
		writeSkill(t, filepath.Join(home, ".claude", "skills", id), "claude")
	}
	r, err := NewRegistry(DefaultRoots(globalDir, home, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	r = r.WithConfig(config.Skills{Roots: []string{filepath.Join(home, ".claude", "skills"), omp}})
	all, err := r.List(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	shadow := map[string]string{"first": "global:lumencortex", "second": "global:agents", "third": "global:claude", "external": ""}
	for _, s := range all {
		if s.Source == SourceOMP {
			if want, ok := shadow[s.ID]; !ok || s.ShadowedBy != want {
				t.Fatalf("unexpected shadow: %+v", s)
			}
			delete(shadow, s.ID)
		}
	}
	if len(shadow) != 0 {
		t.Fatalf("missing OMP sources: %v", shadow)
	}
	if err := r.SetEnabled(ScopeGlobal, "external", false); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(ScopeProject, "external", true); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(ScopeProject, "first", false); err != nil {
		t.Fatal(err)
	}
	for _, trusted := range []bool{false, true} {
		p, err := r.Prompt(PromptOptions{IncludeProject: trusted})
		if err != nil {
			t.Fatal(err)
		}
		var bodies []string
		for _, s := range p.Eligible {
			bodies = append(bodies, s.Content)
		}
		want := "agents,claude"
		if trusted {
			want = "OMP external," + want
		}
		if strings.Join(bodies, ",") != want {
			t.Fatalf("trusted=%t eligible=%+v", trusted, p.Eligible)
		}
	}
	if err := r.Delete(ScopeGlobal, "external"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("delete of OMP skill: %v", err)
	}
	if err := r.Save(ScopeGlobal, "external", "LC copy"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Content(ScopeGlobal, "external"); err != nil || got != "LC copy" {
		t.Fatalf("LC copy = %q, %v", got, err)
	}
	if data, err := os.ReadFile(filepath.Join(omp, "external", "SKILL.md")); err != nil || string(data) != "OMP external" {
		t.Fatalf("OMP source changed: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(omp), "skills-state.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected OMP state file: %v", err)
	}
}

func TestReadResourceStaysInsideTheSkill(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside.md")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "real", "demo")
	writeSkill(t, real, "---\ndescription: demo\n---\nsee references/guide.md")
	if err := os.MkdirAll(filepath.Join(real, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "references", "guide.md"), []byte("guide text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "logo.bin"), []byte{0x89, 0, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(real, "escape.md")); err != nil {
		t.Fatal(err)
	}
	skillsDir := filepath.Join(root, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The skill is reached through a link, as skill installers lay it out.
	if err := os.Symlink(real, filepath.Join(skillsDir, "demo")); err != nil {
		t.Fatal(err)
	}
	s := Skill{ID: "demo", Path: filepath.Join(skillsDir, "demo", "SKILL.md")}

	if r, err := ReadResource(s, ""); err != nil || !strings.Contains(r.Content, "see references/guide.md") {
		t.Fatalf("SKILL.md=%#v %v", r, err)
	}
	if r, err := ReadResource(s, "references/guide.md"); err != nil || r.Content != "guide text" {
		t.Fatalf("guide=%#v %v", r, err)
	}
	if r, err := ReadResource(s, "references"); err != nil || len(r.Entries) != 1 || r.Entries[0] != "guide.md" {
		t.Fatalf("listing=%#v %v", r, err)
	}
	for _, bad := range []string{"../../outside.md", "/etc/hosts", "escape.md", "logo.bin", "missing.md"} {
		if r, err := ReadResource(s, bad); err == nil {
			t.Fatalf("%s was read: %#v", bad, r)
		}
	}
	big := strings.Repeat("é", MaxResourceBytes)
	if err := os.WriteFile(filepath.Join(real, "big.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadResource(s, "big.md"); err != nil || !r.Truncated || len(r.Content) > MaxResourceBytes {
		t.Fatalf("big: truncated=%v len=%d err=%v", r.Truncated, len(r.Content), err)
	}
}
