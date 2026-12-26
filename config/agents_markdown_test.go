package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMarkdownAgentScopePriorityAndTrust(t *testing.T) {
	home, global := env(t)
	workspace := canon(t, t.TempDir())
	homeDir := filepath.Join(home, ".agents", "agents")
	globalDir := filepath.Join(global, "agents")
	projectFallback := filepath.Join(workspace, ".agents", "agents")
	projectDir := filepath.Join(workspace, ".lumencortex", "agents")
	const header = "---\nname: Audit\ndescription: Review changes.\nuse: delegation\npolicy: read-only\n---\n"
	writeFile(t, filepath.Join(homeDir, "audit.md"), "invalid but shadowed")
	writeFile(t, filepath.Join(homeDir, "home.md"), "---\nname: Home\n---\nHome instructions.")
	writeFile(t, filepath.Join(globalDir, "audit.md"), header+"Global instructions.")
	writeFile(t, filepath.Join(projectFallback, "audit.md"), header+"Fallback instructions.")
	writeFile(t, filepath.Join(projectFallback, "team.md"), "---\nname: Team\n---\nTeam instructions.")
	writeFile(t, filepath.Join(projectDir, "audit.md"), "no frontmatter")
	writeFile(t, filepath.Join(projectDir, "ignored", "nested.md"), "not an agent")
	writeFile(t, filepath.Join(projectDir, "ignored.txt"), "not an agent")
	writeFile(t, filepath.Join(workspace, "lumencortex.yml"), "agents:\n  audit: {enabled: false}\n  team: {effort: low}\n")
	c, err := Load(workspace)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	a, ok := e.Agent("audit")
	if !ok || a.Source != "global" || a.Instructions != "Global instructions." || !a.SpawnEligible() {
		t.Fatalf("untrusted definition or override applied: %+v", a)
	}
	if _, ok := e.Agent("team"); ok {
		t.Fatal("untrusted project added an agent")
	}
	if a, ok := e.Agent("home"); !ok || a.Instructions != "Home instructions." {
		t.Fatalf("home fallback missing: %+v", a)
	}
	writeFile(t, filepath.Join(global, "lumencortex.yaml"), fmt.Sprintf("trustedWorkspaces: [%q]\n", workspace))
	if _, err := Load(workspace); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "audit.md") {
		t.Fatalf("invalid trusted Markdown not diagnosed at its path: %v", err)
	}
	writeFile(t, filepath.Join(projectDir, "audit.md"), header+"Project instructions.")
	writeFile(t, filepath.Join(workspace, "lumencortex.yml"), "agents:\n  audit: {effort: high}\n")
	c, err = Load(workspace)
	if err != nil {
		t.Fatal(err)
	}
	e = c.Effective()
	a, ok = e.Agent("audit")
	if !ok || a.Source != "workspace" || a.Instructions != "Project instructions." || !a.SpawnEligible() || a.Effort != EffortHigh {
		t.Fatalf("project definition not selected: %+v", a)
	}
	if a, ok := e.Agent("team"); !ok || a.Source != "workspace" || a.Instructions != "Team instructions." {
		t.Fatalf("trusted fallback missing: %+v", a)
	}
}

func TestMarkdownAgentRoutingOverridesAndDisable(t *testing.T) {
	_, global := env(t)
	writeFile(t, filepath.Join(global, "lumencortex.yaml"), `providers:
  p:
    models: {a: {}, b: {}}
roles:
  default: p/a
  slow: p/b:high
agents:
  helper: {enabled: true, effort: low, model: '@slow', serviceTier: priority}
  security-reviewer: {enabled: true}
  reviewer: {enabled: false}
  sonic: {enabled: false}
`)
	writeFile(t, filepath.Join(global, "agents", "helper.md"), `---
name: Helper
description: Help with implementation.
use: both
policy: workspace
model: [p/a, p/b]
effort: max
serviceTier: none
enabled: false
---
# Instructions

Keep **Markdown** intact.
---
Last line.
`)
	writeFile(t, filepath.Join(global, "agents", "reviewer.md"), "---\ndescription: Only changed files.\n---\nDisabled review.")
	writeFile(t, filepath.Join(global, "agents", "audit.md"), "---\nname: Audit\nmodel: [p/b:low, p/a]\n---\nAudit only.")
	writeFile(t, filepath.Join(global, "agents", "ask.md"), "\xef\xbb\xbf---\r\nname: Planner\r\nmodel: '@slow'\r\n---\r\nPlan only.\r\n")
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	a, ok := e.Agent("helper")
	if !ok || !a.Markdown || !a.ForConversation() || !a.TaskEligible() || a.Delegation != DelegationNone || a.Name != "Helper" ||
		a.Effort != EffortLow || a.ServiceTier != "priority" || !slices.Equal(a.Models, e.Role("slow")) ||
		a.Instructions != "# Instructions\n\nKeep **Markdown** intact.\n---\nLast line." {
		t.Fatalf("merged helper: %+v", a)
	}
	if raw := c.Global().File.Agents["helper"]; raw.Instructions != "" || raw.Name != "" || raw.Use != "" {
		t.Fatalf("discovered metadata leaked into the editable document: %+v", raw)
	}
	if a, ok := e.Agent(AgentAsk); !ok || !a.Builtin || !a.Markdown || a.Name != "Planner" || a.Policy != PolicyReadOnly || a.Delegation != DelegationNone ||
		a.Instructions != "Plan only." || !slices.Equal(a.Models, e.Role("slow")) {
		t.Fatalf("built-in override: %+v", a)
	}
	if a, ok := e.Agent("audit"); !ok || !slices.Equal(a.Models, []AgentModel{{Model: "p/b", Effort: EffortLow}, {Model: "p/a"}}) {
		t.Fatalf("Markdown candidate list: %+v", a)
	}
	for _, id := range []string{AgentReviewer, AgentSonic, AgentThreadHistorian} {
		if _, ok := e.Agent(id); ok {
			t.Errorf("disabled agent %q is discoverable", id)
		}
	}
	i := slices.IndexFunc(e.DisabledAgents, func(a AgentInfo) bool { return a.ID == AgentReviewer })
	if i < 0 || e.DisabledAgents[i].Instructions != "Disabled review." || !slices.Equal(e.DisabledAgents[i].Models, e.Role("slow")) {
		t.Fatalf("disabled reviewer not available to the editor: %+v", e.DisabledAgents)
	}
	e.DisabledAgents[i].Models[0].Model = "edited"
	if c.Effective().DisabledAgents[i].Models[0].Model != "p/b" {
		t.Fatal("editor mutation changed the disabled catalog")
	}
	if a, ok := e.Agent(AgentSecurityReviewer); !ok || !a.SpawnEligible() || !slices.Equal(a.Models, e.Role("slow")) {
		t.Fatalf("enabled specialist: %+v", a)
	}
}

func TestWorkspacePreflightUsesSelectedGlobalFormat(t *testing.T) {
	_, global := env(t)
	ws := canon(t, t.TempDir())
	path := filepath.Join(global, "lumencortex.yml")
	writeFile(t, path, fmt.Sprintf("trustedWorkspaces: [%q]\nagents:\n  other-project: {model: other/local}\n", ws))
	doc, err := ReadDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateGlobalForWorkspace(doc.File, ws); err != nil {
		t.Fatalf("dormant YAML override treated as a JSON definition: %v", err)
	}
	writeFile(t, filepath.Join(global, FileName), "{}")
	if err = ValidateGlobalForWorkspace(doc.File, ws); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("accepted ambiguous global files: %v", err)
	}
}

func TestAgentCatalogAllDelegationDisabled(t *testing.T) {
	_, global := env(t)
	writeFile(t, filepath.Join(global, "lumencortex.yaml"), `agents:
  explore: {enabled: false}
  reviewer: {enabled: false}
  worker: {enabled: false}
  sonic: {enabled: false}
`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	for _, eligible := range []func(AgentInfo) bool{AgentInfo.SpawnEligible, AgentInfo.TaskEligible} {
		if got := e.DelegationAgents(eligible); got == nil || len(got) != 0 {
			t.Fatalf("disabled catalog must be explicitly empty: %#v", got)
		}
	}
}

func TestMarkdownAgentStrictFrontmatterAndLimits(t *testing.T) {
	_, global := env(t)
	path := filepath.Join(global, "agents", "writer.md")
	for _, header := range []string{
		"name: A\nname: B", "name: &alias A", "name: 123", "name: null", "name: '  '", "unknown: true",
		"enabled: 'false'", "serviceTier: fast", "effort: extreme", "use: task", "policy: write", "use: delegation\npolicy: workspace",
		"description: Review\nuse: both\npolicy: full", "model: ['@slow']", "model: '@?'", "model: []", "model: [p/m, p/m]",
		"instructions: inline", "models: [{model: p/m}]", "delegation: isolated", "description: " + strings.Repeat("é", MaxAgentDescriptionSize/2+1),
	} {
		writeFile(t, path, "---\n"+header+"\n---\nBody.")
		if _, err := Load(""); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("invalid header %.60q: %v", header, err)
		}
	}
	for _, raw := range []string{"---\nname: Unclosed\n", "---\nname: Invalid\n---\n\xff", "---\nname: Large\n---\n" + strings.Repeat("x", MaxAgentInstructions+1)} {
		writeFile(t, path, raw)
		if _, err := Load(""); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("invalid Markdown %.40q: %v", raw, err)
		}
	}
	writeFile(t, path, "---\ndescription: "+strings.Repeat("é", MaxAgentDescriptionSize/2)+"\n---\n"+strings.Repeat("x", MaxAgentInstructions))
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	a, ok := c.Effective().Agent("writer")
	if !ok || len(a.Description) != MaxAgentDescriptionSize || len(a.Instructions) != MaxAgentInstructions {
		t.Fatalf("unexpected byte sizes: %d, %d", len(a.Description), len(a.Instructions))
	}
}

func TestMarkdownAgentIdentityAndAuthority(t *testing.T) {
	for _, tc := range []struct{ id, header string }{
		{"bad.id", "name: Bad"}, {"other", "name: ' Reviewer '"}, {"ask", "policy: full"},
		{"worker", "use: conversation"}, {"reviewer", "policy: workspace"}, {"sonic", "use: both"},
	} {
		_, global := env(t)
		writeFile(t, filepath.Join(global, "agents", tc.id+".md"), "---\n"+tc.header+"\n---\nBody.")
		if _, err := Load(""); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("accepted %s / %s: %v", tc.id, tc.header, err)
		}
	}
}

func TestGlobalAgentOverrideRequiresTrustedDefinition(t *testing.T) {
	_, global := env(t)
	workspace := canon(t, t.TempDir())
	const override = "agents:\n  local: {enabled: true, effort: low}\n"
	path := filepath.Join(global, "lumencortex.yaml")
	writeFile(t, path, override)
	writeFile(t, filepath.Join(workspace, ".lumencortex", "agents", "local.md"), "---\nname: Local\npolicy: read-only\n---\nLocal instructions.")
	c, err := Load(workspace)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	if _, ok := e.Agent("local"); ok || !slices.ContainsFunc(e.Warnings, func(w Warning) bool { return w.Code == WarnAgentNotFound && w.Key == "agents.local" }) {
		t.Fatalf("missing agent must stay dormant: %+v", e.Warnings)
	}
	writeFile(t, path, override+fmt.Sprintf("trustedWorkspaces: [%q]\n", workspace))
	c, err = Load(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := c.Effective().Agent("local"); !ok || !a.Markdown || a.Source != "workspace" || a.Policy != PolicyReadOnly || a.Effort != EffortLow {
		t.Fatalf("project override not applied: %+v", a)
	}
	writeFile(t, filepath.Join(workspace, "lumencortex.yaml"), "agents:\n  typo: {enabled: true}\n")
	if _, err := Load(workspace); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("project YAML override created an agent without a definition: %v", err)
	}
}

func TestMarkdownAgentMergedLimit(t *testing.T) {
	_, global := env(t)
	ids := make([]string, MaxCustomAgents)
	for i := range ids {
		ids[i] = fmt.Sprintf(`"a%d": {}`, i)
	}
	writeFile(t, filepath.Join(global, FileName), `{"agents": {`+strings.Join(ids, ",")+`}}`)
	writeFile(t, filepath.Join(global, "agents", "extra.md"), "---\nname: Extra\n---\nBody.")
	if _, err := Load(""); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "across all layers") {
		t.Fatalf("combined catalog limit: %v", err)
	}
}

func TestAgentRoleDefaultWithoutExplicitYAMLRole(t *testing.T) {
	_, global := env(t)
	writeFile(t, filepath.Join(global, "lumencortex.yaml"), `providers:
  p:
    models: {a: {toolCalling: false}, b: {}, c: {}}
agents:
  agent: {model: [p/c]}
  worker: {effort: low}
`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	for _, id := range []string{AgentExplore, AgentWorker, AgentReviewer, AgentSonic} {
		if a, ok := e.Agent(id); !ok || !slices.Equal(a.Models, []AgentModel{{Model: "p/b"}}) {
			t.Fatalf("%s must inherit @default, not the parent override: %+v", id, a)
		}
	}
}
