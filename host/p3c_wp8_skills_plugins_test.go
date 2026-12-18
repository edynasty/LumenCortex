package host_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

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
