package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestHostEventSearchUsesOpaqueCursorAndFailsClosed(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	trustOpen(t, r)
	ctx := t.Context()
	session, err := r.CreateSession(ctx, "search history")
	if err != nil {
		t.Fatal(err)
	}
	attach(t, r, session.ID, "search-1")
	attach(t, r, session.ID, "search-2")
	q := RuntimeEventSearchQuery{SessionID: session.ID, Search: "HUB.COMMAND.ACCEPTED", Limit: 1}
	first, err := r.ResumeRuntimeEvents(ctx, q)
	if err != nil || len(first.Events) != 1 || first.Events[0].Type != "hub.command.accepted" || !first.HasMore || first.Cursor == "" {
		t.Fatalf("first search page: %+v, %v", first, err)
	}
	q.After = first.Cursor
	second, err := r.ResumeRuntimeEvents(ctx, q)
	if err != nil || len(second.Events) != 1 || second.Events[0].ID == first.Events[0].ID || second.HasMore {
		t.Fatalf("second search page: %+v, %v", second, err)
	}
	wrongFilter := q
	wrongFilter.Search = "another search"
	if page, err := r.ResumeRuntimeEvents(ctx, wrongFilter); hostCode(err) != hostapi.CodeCursorScopeMismatch || len(page.Events) != 0 {
		t.Fatalf("cross-filter cursor: %+v, %v", page, err)
	}
	r.eventKnown = func(string) bool { return false }
	if page, err := r.ResumeRuntimeEvents(ctx, q); !errors.Is(err, ErrEventTypeUnsupported) || hostCode(err) != hostapi.CodeNotSupported || len(page.Events) != 0 {
		t.Fatalf("unreviewed required event: %+v, %v", page, err)
	}
	r.eventKnown = nil
}

func TestHostHealthReadsAppliedBudgetAndNeverSerializesAPath(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	ctx := t.Context()
	got, err := r.Health(ctx)
	if err != nil || got == nil {
		t.Fatalf("health: %+v, %v", got, err)
	}
	wire, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"database":{"kind":"workspace_store"}`) || strings.Contains(string(wire), "path") || strings.Contains(string(wire), "lumencortex.db") {
		t.Fatalf("health leaks a location or has the wrong database kind: %s", wire)
	}
	var closed Runtime
	if got, err := closed.Health(ctx); got != nil || err != nil {
		t.Fatalf("health without workspace: %+v, %v", got, err)
	}
}

func TestHostSkillsReadOMPGlobalSource(t *testing.T) {
	path := useConfigDir(t)
	agent := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	writeFile(t, path, fmt.Sprintf(`{"skills":{"roots":[%q]}}`, filepath.Join(agent, "skills")))
	const body = "# OMP skill\n"
	writeFile(t, filepath.Join(agent, "skills", "omp-demo", "SKILL.md"), body)
	r, _ := openHostRuntime(t)
	trustOpen(t, r)
	items, err := r.Skills(t.Context(), "effective")
	if err != nil || len(items) != 1 {
		t.Fatalf("effective skills: %+v, %v", items, err)
	}
	item := items[0]
	if item.ID != "omp-demo" || item.Scope != "global" || item.Source != "omp" || !item.ReadOnly {
		t.Fatalf("OMP identity: %+v", item)
	}
	identity := SkillContentIdentity{CatalogScope: "effective", SkillScope: item.Scope, Source: item.Source, ID: item.ID, Basis: item.Basis}
	if content, err := r.SkillContent(t.Context(), identity); err != nil || content != body {
		t.Fatalf("OMP content %q, err=%v", content, err)
	}
}

func TestHostSkillsReadPagesAndBindContentToTheListedSource(t *testing.T) {
	useConfigDir(t)
	r, root := openHostRuntime(t)
	trustOpen(t, r)
	ctx := t.Context()
	const body = "---\nname: Project skill\ndescription: A test skill\n---\n\nRead the project guide.\n"
	if err := r.SaveSkill("project", "preferred", body); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, ".agents", "skills", "preferred", "SKILL.md"), "# Shadowed source\n")
	// Exceed the Host's maximum page of 200 without hitting any per-root limit.
	for _, source := range []string{".agents", ".lumencortex"} {
		for i := range 100 {
			writeFile(t, filepath.Join(root, source, "skills", fmt.Sprintf("%s-%03d", source[1:], i), "SKILL.md"), body)
		}
	}
	items, err := r.Skills(ctx, "project")
	if err != nil || len(items) != 202 {
		t.Fatalf("project skills: got %d, want 202, err=%v", len(items), err)
	}
	index := slices.IndexFunc(items, func(s Skill) bool { return s.ID == "preferred" && s.Source == "lumencortex" })
	if index < 0 || items[index].Basis == "" || items[len(items)-1].Basis != items[0].Basis {
		t.Fatalf("missing preferred source or consistent catalog basis (index %d)", index)
	}
	item := items[index]
	identity := SkillContentIdentity{CatalogScope: "project", SkillScope: item.Scope, Source: item.Source, ID: item.ID, Basis: item.Basis}
	if content, err := r.SkillContent(ctx, identity); err != nil || content != body {
		t.Fatalf("listed content %q, err=%v", content, err)
	}
	shadow := identity
	shadow.Source = "agents"
	if content, err := r.SkillContent(ctx, shadow); hostCode(err) != hostapi.CodePreconditionFailed || content != "" {
		t.Fatalf("shadowed content %q, err=%v", content, err)
	}
	if err := r.SaveSkill("project", item.ID, body+"Updated guide.\n"); err != nil {
		t.Fatal(err)
	}
	if content, err := r.SkillContent(ctx, identity); hostCode(err) != hostapi.CodePreconditionFailed || content != "" {
		t.Fatalf("stale content %q, err=%v", content, err)
	}
	fresh, err := r.Skills(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	identity.Basis = fresh[0].Basis
	if content, err := r.SkillContent(ctx, identity); err != nil || content != body+"Updated guide.\n" {
		t.Fatalf("fresh content %q, err=%v", content, err)
	}
}
