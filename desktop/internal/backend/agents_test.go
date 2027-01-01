package backend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

// useCatalogDir gives the test its own global configuration directory holding a two-model catalog,
// and returns the path of its lumencortex.json.
func useCatalogDir(t *testing.T) string {
	t.Helper()
	path := useConfigDir(t)
	writeTestCatalog(t, path, "http://127.0.0.1:1/v1", "test/a")
	return path
}

func agentIDs(catalog AgentCatalog) []string {
	out := make([]string, len(catalog.Agents))
	for i, agent := range catalog.Agents {
		out[i] = agent.ID
	}
	return out
}

func findAgent(t *testing.T, catalog AgentCatalog, id string) AgentEntry {
	t.Helper()
	for _, agent := range catalog.Agents {
		if agent.ID == id {
			return agent
		}
	}
	t.Fatalf("agent %q not in %v", id, agentIDs(catalog))
	return AgentEntry{}
}

// Disabled definitions remain visible in settings but cannot be offered for a conversation.
func TestAgentsListsTheCoreCatalog(t *testing.T) {
	useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })

	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	var active, disabled []string
	for _, entry := range catalog.Agents {
		if !entry.Builtin || !entry.Editable || entry.Enabled != nil {
			t.Fatalf("unexpected built-in: %+v", entry)
		}
		if entry.Disabled {
			disabled = append(disabled, entry.ID)
		} else {
			active = append(active, entry.ID)
		}
	}
	if !slices.Equal(active, []string{"ask", "agent", "explore", "worker", "reviewer", "sonic"}) ||
		!slices.Equal(disabled, []string{"security-reviewer", "thread-historian"}) {
		t.Fatalf("active = %v, disabled = %v", active, disabled)
	}
	ask := findAgent(t, catalog, "ask")
	if !ask.Builtin || ask.Source != "builtin" || ask.Policy != "read-only" || ask.Delegation != "none" ||
		!ask.ForConversation || ask.Digest == "" || !ask.Editable {
		t.Fatalf("ask = %+v", ask)
	}
	explore := findAgent(t, catalog, "explore")
	if explore.ForConversation || explore.Policy != "read-only" || explore.Models != nil {
		t.Fatalf("explore = %+v", explore)
	}
	if catalog.Limits.MaxCustom != 128 || catalog.Limits.Description != 4096 || catalog.Limits.Instructions != 128<<10 || catalog.Limits.Models != 8 {
		t.Fatalf("limits = %+v", catalog.Limits)
	}
	if catalog.GlobalDigest == "" || catalog.GlobalPath == "" {
		t.Fatalf("digest/path = %q %q", catalog.GlobalDigest, catalog.GlobalPath)
	}
}

// A custom agent is written whole; a built-in accepts only instructions, effort and models.
func TestSaveAgentCreatesAndUpdates(t *testing.T) {
	configPath := useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })

	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	created, err := r.SaveAgent(catalog.GlobalDigest, AgentEntry{
		Name: "Code reviewer", Description: "Reads diffs.", Use: "conversation",
		Policy: "read-only", Delegation: "none", Instructions: "Lead with the risk.",
		Effort: "high", Models: []AgentModelItem{{Model: "test/a", Effort: "low"}, {Model: "test/b"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Agents) != len(catalog.Agents)+1 {
		t.Fatalf("catalog = %v", agentIDs(created))
	}
	custom := findAgent(t, created, "code-reviewer")
	if custom.Builtin || custom.Source != "global" || custom.Name != "Code reviewer" || custom.Effort != "high" ||
		len(custom.Models) != 2 || custom.Models[0].Model != "test/a" || custom.Models[0].Effort != "low" {
		t.Fatalf("custom = %+v", custom)
	}

	// The catalog is the file: a second Runtime sees it.
	reopened := newTestRuntime(t)
	t.Cleanup(func() { reopened.Close() })
	other, err := reopened.Agents()
	if err != nil || !slices.Equal(agentIDs(other), agentIDs(created)) || findAgent(t, other, "code-reviewer").Instructions != "Lead with the risk." {
		t.Fatalf("reopened = %v err=%v", agentIDs(other), err)
	}

	custom.Name = "Diff reviewer"
	updated, err := r.SaveAgent(created.GlobalDigest, custom)
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgent(t, updated, "code-reviewer"); got.Name != "Diff reviewer" || got.ID != "code-reviewer" {
		t.Fatalf("updated = %+v", got)
	}

	// A built-in keeps its identity; instructions, effort and models are written.
	ask := findAgent(t, updated, "ask")
	ask.Instructions = "Answer in one paragraph."
	ask.Models = []AgentModelItem{{Model: "test/b"}}
	edited, err := r.SaveAgent(updated.GlobalDigest, ask)
	if err != nil {
		t.Fatal(err)
	}
	got := findAgent(t, edited, "ask")
	if got.Instructions != "Answer in one paragraph." || len(got.Models) != 1 || got.Policy != "read-only" || got.Name != "Ask" {
		t.Fatalf("edited built-in = %+v", got)
	}
	saved, err := config.ReadDocument(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if entry := saved.File.Agents["ask"]; entry.Policy != "" || entry.Name != "" || len(entry.Models) != 1 {
		t.Fatalf("file entry for ask = %+v", entry)
	}
}

func TestYAMLAgentOverrideKeepsRoleSymbolic(t *testing.T) {
	path := filepath.Join(filepath.Dir(useConfigDir(t)), "lumencortex.yaml")
	writeFile(t, path, `# agent overrides
providers:
  p:
    settings: {baseURL: 'http://127.0.0.1:1/v1'}
    models: {a: {}, b: {}}
roles:
  default: p/a
  audit: [p/b:high, p/a:low]
agents:
  ask: {model: '@audit', serviceTier: priority, enabled: true}
`)
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	catalog, err := r.Agents()
	if err != nil || catalog.GlobalPath != path || !slices.Contains(catalog.Roles, "audit") {
		t.Fatalf("agent catalog: %+v, %v", catalog, err)
	}
	ask := findAgent(t, catalog, "ask")
	if ask.Role != "@audit" || ask.FirstModel != "p/b" || ask.Models != nil || ask.ServiceTier != "priority" {
		t.Fatalf("role flattened or tier missing: %+v", ask)
	}
	ask.ServiceTier = "none"
	catalog, err = r.SaveAgent(catalog.GlobalDigest, ask)
	if err != nil {
		t.Fatal(err)
	}
	raw := readFile(t, path)
	if !strings.Contains(raw, "@audit") || !strings.Contains(raw, "# agent overrides") || !strings.Contains(raw, "enabled: true") || !strings.Contains(raw, "serviceTier: none") || strings.Contains(raw, "instructions:") {
		t.Fatalf("override did not survive editing:\n%s", raw)
	}
	ask.Role = ""
	ask.Models = []AgentModelItem{{Model: "p/a", Effort: "high"}, {Model: "p/b"}}
	catalog, err = r.SaveAgent(catalog.GlobalDigest, ask)
	if err != nil {
		t.Fatal(err)
	}
	entry := findAgent(t, catalog, "ask")
	if entry.Role != "" || entry.FirstModel != "p/a" || !slices.Equal(entry.Models, ask.Models) || !strings.Contains(readFile(t, path), "p/a:high") {
		t.Fatalf("concrete route lost: %+v", entry)
	}
}

func TestAgentGlobalEditPreservesWorkspaceAndLegacyRoutes(t *testing.T) {
	global := useConfigDir(t)
	workspace := canonicalDir(t)
	project := filepath.Join(workspace, "lumencortex.yaml")
	writeFile(t, global, `{
		"providers":{"p":{"settings":{"baseURL":"http://127.0.0.1:1/v1"},"models":{"a":{},"a:high":{},"b":{},"c":{}}}},
		"agents":{
			"ask":{"model":["p/a:high","p/b:low"],"serviceTier":"priority"},
			"agent":{"models":[{"model":"p/b","effort":"high"}]},
			"reviewer":{"model":"p/b"}
		},
		"activeSource":"daily","sources":{"daily":{"agentModels":{"agent":["p/c"]}}}
	}`)
	const local = "agents:\n  ask: {model: p/c, serviceTier: none}\n  reviewer: {model: p/c, effort: high}\n"
	writeFile(t, project, local)
	r := openRuntime(t, workspace)
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.TrustWorkspace(state.GlobalDigest, r.Generation()); err != nil {
		t.Fatal(err)
	}
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, tier string
		models   []AgentModelItem
	}{
		{"ask", "priority", []AgentModelItem{{Model: "p/a:high"}, {Model: "p/b", Effort: "low"}}},
		{"agent", "", []AgentModelItem{{Model: "p/b", Effort: "high"}}},
		{"reviewer", "", []AgentModelItem{{Model: "p/b"}}},
	} {
		entry := findAgent(t, catalog, tc.id)
		if !entry.Editable || !entry.Builtin || entry.FirstModel != "p/c" || entry.Effort != "" || entry.ServiceTier != tc.tier || !slices.Equal(entry.Models, tc.models) {
			t.Fatalf("effective route leaked into global draft: %+v", entry)
		}
		entry.Effort = "medium"
		catalog, err = r.SaveAgent(catalog.GlobalDigest, entry)
		if err != nil {
			t.Fatal(err)
		}
		if got := findAgent(t, catalog, tc.id); !got.Builtin || got.FirstModel != "p/c" || !slices.Equal(got.Models, tc.models) {
			t.Fatalf("unrelated edit changed agent identity or routing: %+v", got)
		}
	}
	file, err := config.ReadDocument(global)
	if err != nil {
		t.Fatal(err)
	}
	ask, main, reviewer := file.File.Agents["ask"], file.File.Agents["agent"], file.File.Agents["reviewer"]
	if !slices.Equal(ask.Model, config.RoleChain{"p/a:high", "p/b:low"}) || ask.ServiceTier != "priority" ||
		!slices.Equal(main.Models, []config.AgentModel{{Model: "p/b", Effort: config.EffortHigh}}) ||
		!slices.Equal(reviewer.Model, config.RoleChain{"p/b"}) || reviewer.Name != "" || reviewer.Policy != "" || reviewer.Use != "" ||
		readFile(t, project) != local {
		t.Fatal("editing effort changed the global routing or copied a workspace definition")
	}
}

func TestYAMLAgentRestoreAndReset(t *testing.T) {
	root := filepath.Dir(useConfigDir(t))
	path := filepath.Join(root, "lumencortex.yaml")
	writeFile(t, path, `providers:
  p:
    settings: {baseURL: 'http://127.0.0.1:1/v1'}
    models: {a: {}, b: {}}
roles:
  default: p/a
  audit: p/b
agents:
  reviewer: {enabled: false, model: '@audit'}
`)
	definition := filepath.Join(root, "agents", "helper.md")
	const markdown = "---\nname: Helper\nenabled: false\nmodel: '@audit'\neffort: high\n---\nDo not inline this prompt.\n"
	writeFile(t, definition, markdown)
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"reviewer", "security-reviewer", "helper"} {
		entry := findAgent(t, catalog, id)
		if !entry.Disabled || entry.ForConversation || !entry.Editable {
			t.Fatalf("disabled entry: %+v", entry)
		}
		if id == "helper" && (!entry.Markdown || entry.Effort != "" || entry.Role != "" || entry.FirstModel != "p/b") {
			t.Fatalf("Markdown defaults became overrides: %+v", entry)
		}
		if id == "reviewer" && (entry.Enabled == nil || *entry.Enabled || entry.Role != "@audit") {
			t.Fatalf("lost disabled override: %+v", entry)
		}
		enabled := true
		entry.Enabled = &enabled
		catalog, err = r.SaveAgent(catalog.GlobalDigest, entry)
		if err != nil {
			t.Fatal(err)
		}
		restored := findAgent(t, catalog, id)
		if restored.Disabled || restored.Enabled == nil || !*restored.Enabled || restored.ForConversation != (id == "helper") {
			t.Fatalf("restored agent: %+v", restored)
		}
	}
	file, err := config.ReadDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := file.File.Agents["helper"]; got.Enabled == nil || !*got.Enabled || got.Name != "" || got.Instructions != "" || got.Model != nil || got.Effort != "" {
		t.Fatalf("copied Markdown into override: %+v", got)
	}
	if got := file.File.Agents["reviewer"]; got.Instructions != "" || !slices.Equal(got.Model, config.RoleChain{"@audit"}) {
		t.Fatalf("copied specialist defaults or expanded role: %+v", got)
	}
	if _, err := r.DeleteAgent(catalog.GlobalDigest, "helper"); !errors.Is(err, ErrBuiltinAgent) {
		t.Fatalf("Markdown deletion: %v", err)
	}
	for _, id := range []string{"reviewer", "security-reviewer", "helper"} {
		catalog, err = r.SaveAgent(catalog.GlobalDigest, AgentEntry{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if got := findAgent(t, catalog, id); got.Enabled != nil || got.Disabled != (id != "reviewer") {
			t.Fatalf("reset did not restore definition: %+v", got)
		}
	}
	if readFile(t, definition) != markdown || strings.Contains(readFile(t, path), "enabled:") {
		t.Fatal("reset changed Markdown or left an enabled override")
	}
}

func TestDisabledWorkspaceMarkdownCannotBePromotedToGlobalAgent(t *testing.T) {
	path := useCatalogDir(t)
	workspace := canonicalDir(t)
	writeFile(t, filepath.Join(workspace, ".lumencortex", "agents", "local-helper.md"), "---\nname: Local helper\nenabled: false\n---\nProject only.\n")
	r := openRuntime(t, workspace)
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.TrustWorkspace(state.GlobalDigest, r.Generation()); err != nil {
		t.Fatal(err)
	}
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	entry := findAgent(t, catalog, "local-helper")
	if !entry.Markdown || !entry.Disabled || entry.Editable || entry.Source != "workspace" {
		t.Fatalf("project definition: %+v", entry)
	}
	before := readFile(t, path)
	enabled := true
	entry.Enabled = &enabled
	entry.Editable = true
	if _, err := r.SaveAgent(catalog.GlobalDigest, entry); !errors.Is(err, ErrWorkspaceAgent) {
		t.Fatalf("workspace promotion: %v", err)
	}
	if readFile(t, path) != before {
		t.Fatal("workspace agent leaked into global configuration")
	}
}

func TestBuiltinSpecialistJSONEditKeepsDelegationCeiling(t *testing.T) {
	useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"reviewer", "security-reviewer"} {
		entry := findAgent(t, catalog, id)
		entry.Instructions = "Review only changed files."
		catalog, err = r.SaveAgent(catalog.GlobalDigest, entry)
		if err != nil {
			t.Fatal(err)
		}
		got := findAgent(t, catalog, id)
		if !got.Builtin || got.ForConversation || got.Disabled != entry.Disabled || got.Policy != "read-only" || got.Instructions != entry.Instructions {
			t.Fatalf("specialist changed after saving: %+v", got)
		}
	}
}

func TestLegacySpecialistCopyRemainsCustom(t *testing.T) {
	path := useConfigDir(t)
	writeFile(t, path, `{"agents":{"reviewer":{"name":"Custom reviewer","instructions":"Keep this."}}}`)
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	entry := findAgent(t, catalog, "reviewer")
	entry.Name = "My reviewer"
	catalog, err = r.SaveAgent(catalog.GlobalDigest, entry)
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgent(t, catalog, entry.ID); got.Builtin || got.Name != entry.Name || got.Instructions != "Keep this." {
		t.Fatalf("legacy copy lost: %+v", got)
	}
	catalog, err = r.DeleteAgent(catalog.GlobalDigest, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgent(t, catalog, entry.ID); !got.Builtin || got.ForConversation {
		t.Fatalf("specialist not restored: %+v", got)
	}
}

func TestSaveAgentRefusesBuiltinFixedFields(t *testing.T) {
	useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]AgentEntry{
		"name":        {ID: "ask", Name: "Questions"},
		"description": {ID: "ask", Description: "Something else"},
		"use":         {ID: "ask", Use: "delegation"},
		"policy":      {ID: "ask", Policy: "full"},
		"delegation":  {ID: "ask", Delegation: "isolated"},
	}
	for field, entry := range cases {
		t.Run(field, func(t *testing.T) {
			if _, err := r.SaveAgent(catalog.GlobalDigest, entry); !errors.Is(err, ErrBuiltinAgent) {
				t.Fatalf("err = %v, want ErrBuiltinAgent", err)
			}
		})
	}
	if _, err := r.DeleteAgent(catalog.GlobalDigest, "ask"); !errors.Is(err, ErrBuiltinAgent) {
		t.Fatalf("delete built-in err = %v", err)
	}
}

// Nothing is written on a stale digest or an invalid agent: the file keeps its exact bytes.
func TestSaveAgentWritesNothingOnStaleDigestOrInvalidAgent(t *testing.T) {
	configPath := useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	before := readFile(t, configPath)

	if _, err := r.SaveAgent("sha256:stale", AgentEntry{Name: "Nope"}); !errors.Is(err, config.ErrConflict) {
		t.Fatalf("stale digest err = %v, want ErrConflict", err)
	}
	if _, err := r.DeleteAgent("sha256:stale", "worker-custom"); !errors.Is(err, config.ErrConflict) {
		t.Fatalf("delete stale digest err = %v, want ErrConflict", err)
	}

	invalid := []AgentEntry{
		{Name: ""},
		{Name: strings.Repeat("n", config.MaxAgentNameChars+1)},
		{Name: "Long instructions", Instructions: strings.Repeat("x", config.MaxAgentInstructions+1)},
		{Name: "Bad model", Models: []AgentModelItem{{Model: "nope"}}},
		{Name: "Bad effort", Effort: "extreme"},
		{Name: "Bad policy", Policy: "root"},
		{Name: "Bad delegation", Delegation: "always"},
		{Name: "Delegation without description", Use: "delegation", Policy: "read-only"},
		{Name: "Delegation without a ceiling", Use: "delegation", Description: "Reads."},
		{Name: "Duplicate models", Models: []AgentModelItem{{Model: "test/a"}, {Model: "test/a"}}},
	}
	for _, entry := range invalid {
		if _, err := r.SaveAgent(catalog.GlobalDigest, entry); err == nil {
			t.Errorf("Save(%q) succeeded", entry.Name)
		}
	}
	if after := readFile(t, configPath); after != before {
		t.Fatalf("a refused save changed the file:\n%s", after)
	}
}

// Core refuses a model the merged catalog does not have, so a save naming one is refused too.
func TestSaveAgentRefusesUnknownCatalogModel(t *testing.T) {
	useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.SaveAgent(catalog.GlobalDigest, AgentEntry{Name: "Ghost", Models: []AgentModelItem{{Model: "ghost/model"}}})
	if !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("err = %v, want ErrInvalidConfig", err)
	}
	// Nothing was written: the daemon still reads the same catalog.
	again, err := r.Agents()
	if err != nil || again.GlobalDigest != catalog.GlobalDigest {
		t.Fatalf("after the refusal: digest %q -> %q, %v", catalog.GlobalDigest, again.GlobalDigest, err)
	}
}

func TestSaveAgentEnforcesTheCustomLimit(t *testing.T) {
	path := useConfigDir(t)
	var seed strings.Builder
	seed.WriteString(`{"agents":{"reviewer":{"name":"Legacy reviewer","enabled":false}`)
	for i := range config.MaxCustomAgents - 2 {
		fmt.Fprintf(&seed, `,"custom-%d":{"name":"Custom %d"}`, i, i)
	}
	seed.WriteString(`}}`)
	writeFile(t, path, seed.String())
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err = r.SaveAgent(catalog.GlobalDigest, AgentEntry{Name: "Last available"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveAgent(catalog.GlobalDigest, AgentEntry{Name: "One too many"}); !errors.Is(err, ErrAgentLimit) {
		t.Fatalf("limit err = %v", err)
	}
}

func TestDeleteAgentRemovesOnlyCustomAgents(t *testing.T) {
	useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err = r.SaveAgent(catalog.GlobalDigest, AgentEntry{Name: "Temporary"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.DeleteAgent(catalog.GlobalDigest, "temporary")
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Agents) != len(catalog.Agents)-1 {
		t.Fatalf("catalog = %v", agentIDs(next))
	}
	if _, err := r.DeleteAgent(next.GlobalDigest, "temporary"); !errors.Is(err, ErrAgentNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
}

// A workspace definition is not the global file's to change; the page shows it read-only.
func TestAgentsMarksWorkspaceDefinitionsReadOnly(t *testing.T) {
	useCatalogDir(t)
	workspace := canonicalDir(t)
	writeFile(t, filepath.Join(workspace, config.FileName), `{"agents": {"local-helper": {"name": "Local helper", "instructions": "Read only."}}}`)
	r := openRuntime(t, workspace)
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	// The workspace is not trusted, so Core dropped the entry with a warning instead of merging it.
	if _, ok := findAgentOpt(catalog, "local-helper"); ok {
		t.Fatalf("an untrusted workspace agent was merged: %v", agentIDs(catalog))
	}
}

func findAgentOpt(catalog AgentCatalog, id string) (AgentEntry, bool) {
	for _, agent := range catalog.Agents {
		if agent.ID == id {
			return agent, true
		}
	}
	return AgentEntry{}, false
}

// "Use: both" is a delegation agent to Core: it never delegates further, caps its policy at
// read-only or workspace, and needs a description. A save round-trips.
func TestSaveAgentBothUseClearsDelegation(t *testing.T) {
	configPath := useCatalogDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := r.SaveAgent(catalog.GlobalDigest, AgentEntry{
		Name: "Hybrid", Description: "Runs a thread or a child.", Use: "both",
		Policy: "read-only", Delegation: "isolated", Instructions: "Be brief.",
	})
	if err != nil {
		t.Fatalf("a both agent could not be saved: %v", err)
	}
	hybrid := findAgent(t, saved, "hybrid")
	if hybrid.Delegation != "none" || !hybrid.ForConversation || hybrid.Policy != "read-only" {
		t.Fatalf("hybrid = %+v", hybrid)
	}
	document, err := config.ReadDocument(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if entry := document.File.Agents["hybrid"]; entry.Delegation != "" || entry.Use != config.AgentUseBoth {
		t.Fatalf("file entry = %+v", entry)
	}

	// Saving the loaded entry again (what the editor does) also succeeds.
	if _, err := r.SaveAgent(saved.GlobalDigest, hybrid); err != nil {
		t.Fatalf("re-save: %v", err)
	}

	// Core refuses these, so the page refuses them before writing.
	for _, entry := range []AgentEntry{
		{Name: "Hybrid full", Description: "Runs both.", Use: "both", Policy: "full"},
		{Name: "Hybrid bare", Use: "both", Policy: "read-only"},
	} {
		if _, err := r.SaveAgent(saved.GlobalDigest, entry); !errors.Is(err, ErrInvalidAgent) {
			t.Fatalf("%q err = %v, want ErrInvalidAgent", entry.Name, err)
		}
	}
}

// Core refuses an unknown agent and a delegation-only agent before anything is written, with the typed
// reasons the page maps to "pick another agent".
func TestStartAgentRefusesUnknownAndDelegationOnlyAgents(t *testing.T) {
	configPath := useCatalogDir(t)
	r := openRuntime(t, canonicalDir(t))
	session, err := r.CreateSession(context.Background(), "pick an agent")
	if err != nil {
		t.Fatal(err)
	}
	var refusal *StartRefusal
	if _, err := r.StartAgent(context.Background(), session.ID, AgentConfig{Agent: "missing"}); !errors.As(err, &refusal) || refusal.Reason != hostapi.StartUnknownAgent {
		t.Fatalf("unknown agent err = %v, want the unknown_agent refusal", err)
	}
	if _, err := r.StartAgent(context.Background(), session.ID, AgentConfig{Agent: "explore"}); !errors.As(err, &refusal) || refusal.Reason != hostapi.StartAgentIneligible {
		t.Fatalf("delegation-only err = %v, want the agent_ineligible refusal", err)
	}
	current, err := r.GetSession(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status == "running" {
		t.Fatal("a rejected Start changed the session state")
	}
	_ = configPath
}

// A saved custom agent is what a run pins: the thread reports it back in SessionInfo.Agent.
func TestStartAgentPinsTheCatalogAgent(t *testing.T) {
	configPath := useCatalogDir(t)
	r := openRuntime(t, canonicalDir(t))
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err = r.SaveAgent(catalog.GlobalDigest, AgentEntry{
		Name: "Reader", Policy: "read-only", Delegation: "none", Instructions: "Read only.",
		Models: []AgentModelItem{{Model: "test/a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := findAgent(t, catalog, "reader")
	session, err := r.CreateSession(context.Background(), "read something")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(context.Background(), session.ID, AgentConfig{Agent: reader.ID, Policy: "read-only", MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	current, err := r.GetSession(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Agent != "reader" {
		t.Fatalf("session agent = %q, want reader", current.Agent)
	}
	if current.ModelRef != "test/a" {
		t.Fatalf("session model = %q, want the agent's first model", current.ModelRef)
	}
	_ = configPath
}

// The presets are Core's compiled-in specialists, and their model lists come from the oh-my-pi
// model roles of this machine, filtered to the merged catalog. Nothing is written to the catalog.
func TestAgentPresetsUseCoreDefinitionsAndOMPRoles(t *testing.T) {
	useCatalogDir(t)
	ompDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", ompDir)
	writeFile(t, filepath.Join(ompDir, "config.yml"), `modelRoles:
  slow:
    - test/a:high
    - test/b:xhigh
  smol: test/b:low
`)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })

	presets, err := r.AgentPresets()
	if err != nil {
		t.Fatal(err)
	}
	if len(presets) != 4 {
		t.Fatalf("presets = %d, want 4", len(presets))
	}
	byID := map[string]AgentEntry{}
	for _, preset := range presets {
		byID[preset.ID] = preset
		if preset.Builtin || preset.Source != "preset" || !preset.Editable || preset.Digest != "" {
			t.Fatalf("preset %q is not an unsaved draft: %+v", preset.ID, preset)
		}
		if preset.Instructions == "" || preset.Description == "" {
			t.Fatalf("preset %q has no text: %+v", preset.ID, preset)
		}
	}
	reviewer := byID["reviewer"]
	if reviewer.Use != "both" || reviewer.Policy != "read-only" || reviewer.Effort != "high" || reviewer.OMPRole != "slow" {
		t.Fatalf("reviewer = %+v", reviewer)
	}
	wantReviewer := []AgentModelItem{{Model: "test/a", Effort: "high"}, {Model: "test/b", Effort: "xhigh"}}
	if !slices.Equal(reviewer.Models, wantReviewer) {
		t.Fatalf("reviewer models = %v, want %v", reviewer.Models, wantReviewer)
	}
	if sonic := byID["sonic"]; sonic.Use != "delegation" || sonic.Policy != "workspace" || sonic.Effort != "low" ||
		!slices.Equal(sonic.Models, []AgentModelItem{{Model: "test/b", Effort: "low"}}) {
		t.Fatalf("sonic = %+v", sonic)
	}
	if security := byID["security-reviewer"]; security.Models != nil || security.OMPRole != "" {
		t.Fatalf("security-reviewer has no OMP role but got %+v", security)
	}
	if historian := byID["thread-historian"]; historian.Use != "delegation" || historian.Policy != "read-only" ||
		historian.ForConversation || historian.Delegation != "none" {
		t.Fatalf("thread-historian = %+v", historian)
	}
	// Reading the legacy templates must not replace the actual built-in specialists.
	catalog, err := r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgent(t, catalog, "reviewer"); !got.Builtin || got.ForConversation || got.Models != nil {
		t.Fatalf("reading presets changed the specialist: %+v", got)
	}
}

// Without an oh-my-pi config every preset inherits the default model list.
func TestAgentPresetsWithoutOMPConfigInheritModels(t *testing.T) {
	useCatalogDir(t)
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })

	presets, err := r.AgentPresets()
	if err != nil {
		t.Fatal(err)
	}
	for _, preset := range presets {
		if preset.Models != nil {
			t.Fatalf("preset %q has models without an OMP config: %v", preset.ID, preset.Models)
		}
	}
}
