package host_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

func TestWP8SkillsContentUsesListedOMPIdentity(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	dir := filepath.Join(agent, "skills", "demo")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const body = "# OMP instructions\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil, harnessOptions{trusted: true, grants: []string{hostapi.CapHandshake, hostapi.CapWorkspace, hostapi.CapWP8SkillsList, hostapi.CapWP8SkillsContent}})
	cfg, err := config.Load(h.workspace)
	if err != nil {
		t.Fatal(err)
	}
	doc := cfg.Global()
	doc.File.Skills = &config.Skills{Roots: []string{filepath.Join(agent, "skills")}}
	if _, err := config.Save(doc.Path, doc.File, doc.Digest); err != nil {
		t.Fatal(err)
	}
	ctx, ws := t.Context(), h.client.Workspace()
	listReq := hostapi.WP8SkillsListRequest{Scope: ws, CatalogScope: "global"}
	list, err := h.client.WP8SkillsList(ctx, listReq)
	if err != nil || len(list.Items) != 1 || list.Basis == "" {
		t.Fatalf("global catalog: %+v, %v", list, err)
	}
	item := list.Items[0]
	if item.ID != "demo" || item.Scope != "global" || item.Source != "omp" || !item.ReadOnly || !item.Enabled {
		t.Fatalf("unexpected OMP identity: %+v", item)
	}
	req := hostapi.WP8SkillsContentRequest{Scope: ws, CatalogScope: "global", SkillScope: item.Scope, Source: item.Source, ID: item.ID, Basis: list.Basis}
	got, err := h.client.WP8SkillsContent(ctx, req)
	if err != nil || got.Content != body || got.Identity.Source != "omp" || got.Identity.Scope != "global" {
		t.Fatalf("OMP content: %+v, %v", got, err)
	}
	if err := h.engine.SaveSkill("global", "demo", "LC instructions"); err != nil {
		t.Fatal(err)
	}
	list, err = h.client.WP8SkillsList(ctx, listReq)
	if err != nil || len(list.Items) != 2 || list.Items[1].ShadowedBy != "global:lumencortex" {
		t.Fatalf("shadowed catalog: %+v, %v", list, err)
	}
	req.Basis = list.Basis
	if got, err := h.client.WP8SkillsContent(ctx, req); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || got.Content != "" {
		t.Fatalf("shadowed OMP content: %+v, %v", got, err)
	}
	req.CatalogScope, req.SkillScope = "project", "project"
	if _, err := h.client.WP8SkillsContent(ctx, req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("project OMP identity should be invalid: %v", err)
	}
}

func TestWP8PluginsSuiteSkillsRefusesShadowedAndStaleSource(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{trusted: true, grants: []string{hostapi.CapHandshake, hostapi.CapWorkspace, hostapi.CapWP8SkillsList, hostapi.CapWP8SkillsContent}})
	if err := h.engine.SaveSkill("project", "demo", "# preferred\n"); err != nil {
		t.Fatal(err)
	}
	shadow := filepath.Join(h.workspace, ".agents", "skills", "demo")
	if err := os.MkdirAll(shadow, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadow, "SKILL.md"), []byte("# shadowed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(method string, in any) (json.RawMessage, error) {
		t.Helper()
		wire, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return h.server.Call(context.Background(), method, wire)
	}
	var list hostapi.WP8SkillsListResponse
	request := func() hostapi.WP8SkillsListResponse {
		t.Helper()
		data, err := call(hostapi.MethodWP8SkillsList, hostapi.WP8SkillsListRequest{Scope: h.client.Workspace(), CatalogScope: "project"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), h.workspace) || strings.Contains(string(data), "\"realPath\"") || strings.Contains(string(data), "\"path\"") || strings.Contains(string(data), "\"root\"") {
			t.Fatal("catalog returned private filesystem location")
		}
		var out hostapi.WP8SkillsListResponse
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Items) != 2 || out.Items[1].ShadowedBy == "" || out.Basis == "" {
			t.Fatalf("catalog did not preserve precedence: %+v", out)
		}
		return out
	}
	list = request()
	a := hostapi.WP8SkillsContentRequest{Scope: h.client.Workspace(), CatalogScope: "project", SkillScope: "project", Source: "agents", ID: "demo", Basis: list.Basis}
	data, err := call(hostapi.MethodWP8SkillsContent, a)
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || len(data) != 0 {
		t.Fatalf("shadowed same-name source: %q, %v", data, err)
	}
	a.Source = "lumencortex"
	data, err = call(hostapi.MethodWP8SkillsContent, a)
	var got hostapi.WP8SkillsContentResponse
	if err != nil || json.Unmarshal(data, &got) != nil || got.Content != "# preferred\n" || got.Revision == "" {
		t.Fatalf("selected source: %q, %v", data, err)
	}
	if err := h.engine.SaveSkill("project", "demo", "# changed\n"); err != nil {
		t.Fatal(err)
	}
	data, err = call(hostapi.MethodWP8SkillsContent, a)
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || len(data) != 0 {
		t.Fatalf("old basis crossed content change: %q, %v", data, err)
	}
	a.Basis = request().Basis
	data, err = call(hostapi.MethodWP8SkillsContent, a)
	if err != nil || json.Unmarshal(data, &got) != nil || got.Content != "# changed\n" {
		t.Fatalf("refreshed source: %q, %v", data, err)
	}
}
