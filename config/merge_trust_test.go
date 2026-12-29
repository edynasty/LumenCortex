package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGlobalPreflightWithoutTrustedProject(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, FileName), "{}")
	// Never allow an untrusted document to fix or block global edits.
	writeFile(t, filepath.Join(ws, "lumencortex.yaml"), "not: [valid")
	const base = `{"providers":{"p":{"models":{"ok":{},"judge":{"toolCalling":false}}},"a":{"package":"anthropic-messages","models":{"m":{}}}},`
	for _, root := range []string{"", ws} {
		for _, tc := range []struct{ fields, hint string }{
			{`"roles":{"slow":["p/ok:low","p/ok:high"]}`, "twice"},
			{`"roles":{"plan":"p/missing"}`, "roles.plan"},
			{`"agents":{"ask":{"model":"p/missing"}}`, "agents.ask.model"},
			{`"roles":{"default":"p/judge"}`, "does not call tools"},
			{`"model":"p/judge"`, "does not call tools"},
			{`"title":{"model":"p/missing"}`, "title.model"},
			{`"compaction":{"model":"@missing"}`, "compaction.model"},
			{`"execution":{"watchdog":{"model":"p/missing"}}`, "auxiliary model"},
			{`"roles":{"default":"a/m"},"agents":{"ask":{"serviceTier":"flex"}}`, "agents.ask.serviceTier"},
			{`"roles":{"default":"p/ok"}`, ""},
		} {
			f, err := Parse([]byte(base + tc.fields + `}`))
			if err != nil {
				t.Fatalf("parse %s: %v", tc.fields, err)
			}
			err = ValidateGlobalForWorkspace(f, root)
			if tc.hint == "" {
				if err != nil {
					t.Errorf("valid global edit refused: %v", err)
				}
			} else if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), tc.hint) {
				t.Errorf("workspace=%q %s: wanted %q, got %v", root, tc.fields, tc.hint, err)
			}
		}
	}
}

func TestGlobalPreflightWithShadowingProject(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, FileName), "{}")
	project := filepath.Join(ws, FileName)
	writeFile(t, project, `{"roles":{"default":"p/a"},"providers":{"q":{"models":{"b":{}}}}}`)
	f, err := Parse([]byte(`{"providers":{"p":{"models":{"a":{}}}},"roles":{"default":["p/a:low","p/a:high"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	f.TrustedWorkspaces = []string{ws}
	for _, root := range []string{"", ws} {
		if err := ValidateGlobalForWorkspace(f, root); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "twice") {
			t.Fatalf("workspace=%q: accepted duplicate global model: %v", root, err)
		}
	}
	f.Roles["default"] = RoleChain{"q/b"}
	if err := ValidateGlobalForWorkspace(f, ws); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("project provider satisfied a global role: %v", err)
	}
	f.Roles["default"] = RoleChain{"p/a"}
	if err := ValidateGlobalForWorkspace(f, ws); err != nil {
		t.Fatal(err)
	}
	writeFile(t, project, `{"roles":{"default":"q/missing"}}`)
	if err := ValidateGlobalForWorkspace(f, ws); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("trusted project was not checked: %v", err)
	}
}

func TestUntrustedAgentSelectionRemovesRoleConflict(t *testing.T) {
	const global = `{"providers":{"p":{"models":{"a":{}}},"q":{"package":"anthropic-messages","models":{"b":{}}}},
		"roles":{"default":"p/a"},"agents":{"ask":{"serviceTier":"flex"}}}`
	e, err := loadedGlobal(t, global, nil, `{"roles":{"default":"q/b"},"agents":{"ask":{"model":"p/a"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	ask, ok := e.Agent(AgentAsk)
	if !ok || len(ask.Models) != 1 || ask.Models[0].Model != "p/a" || ask.ServiceTier != "flex" || e.Model != "q/b" {
		t.Fatalf("compatible foreground routes changed: ask=%+v default=%s", ask, e.Model)
	}
	if slices.ContainsFunc(e.Warnings, func(w Warning) bool { return w.Code == WarnUntrustedOverride }) {
		t.Fatalf("compatible selections warned: %+v", e.Warnings)
	}
}

func TestUntrustedAgentRoutesCannotBreakGlobalCatalog(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, "lumencortex.yaml"), `providers:
  p:
    models: {a: {}, b: {}, judge: {toolCalling: false}}
  q:
    package: anthropic-messages
    models: {c: {}}
roles: {default: p/a, plan: p/b, foreign: q/c}
agents:
  agent: {serviceTier: flex}
  ask: {serviceTier: scale}
  worker: {model: p/b, serviceTier: flex}
`)
	writeFile(t, filepath.Join(ws, "lumencortex.yaml"), `roles: {default: q/c, plan: q/c, smol: p/b:high}
agents:
  worker: {model: '@foreign'}
  ask: {model: q/c}
  explore: {model: p/judge}
  sonic: {model: [p/a:low, p/a:high]}
  agent: {model: p/missing}
`)
	c, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	for id, want := range map[string]ModelRef{AgentDefault: "p/a", AgentAsk: "p/b", AgentWorker: "p/b", AgentExplore: "p/b", AgentSonic: "p/b"} {
		a, ok := e.Agent(id)
		if !ok || len(a.Models) != 1 || a.Models[0].Model != want || a.Source == "workspace" {
			t.Errorf("%s route or identity changed: %+v", id, a)
		}
	}
	if e.Model != "p/a" || e.Role("smol")[0].Effort != EffortHigh {
		t.Fatalf("wrong restored or retained foreground route: %+v", e.Roles)
	}
	for _, key := range []string{"roles.default", "roles.plan", "agents.worker", "agents.ask", "agents.explore", "agents.sonic", "agents.agent"} {
		if !slices.ContainsFunc(e.Warnings, func(w Warning) bool {
			return w.Key == key && w.Code == WarnUntrustedOverride && errors.Is(w.Err, ErrUntrustedOverride)
		}) {
			t.Errorf("missing warning for %s: %+v", key, e.Warnings)
		}
	}
}

func TestUntrustedLegacyAndSharedAgentRouting(t *testing.T) {
	home, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, FileName), `{"model":"p/default","providers":{"p":{"models":{"default":{},"judge":{"toolCalling":false}}},"q":{"package":"anthropic-messages","models":{"other":{}}}}}`)
	writeFile(t, filepath.Join(home, ".agents", "agents", "review.md"), "---\npolicy: read-only\nserviceTier: flex\n---\nGlobal review.")
	for _, model := range []string{"q/other", "p/judge"} {
		writeFile(t, filepath.Join(ws, FileName), fmt.Sprintf(`{"model":%q,"agents":{"worker":{"models":[{"model":"p/judge"}]}}}`, model))
		c, err := Load(ws)
		if err != nil {
			t.Fatal(err)
		}
		e := c.Effective()
		a, ok := e.Agent("review")
		if !ok || !a.Markdown || a.ServiceTier != "flex" || e.Model != "p/default" || len(a.Models) != 1 || a.Models[0].Model != e.Model {
			t.Fatalf("untrusted model changed global definition: %+v, %+v", a, e.Roles)
		}
		for _, key := range []string{"model", "agents.worker"} {
			if !slices.ContainsFunc(e.Warnings, func(w Warning) bool { return w.Key == key && w.Code == WarnUntrustedOverride }) {
				t.Errorf("missing warning for %s: %+v", key, e.Warnings)
			}
		}
	}
}

func TestUntrustedRoleCannotInvalidateSelectedSource(t *testing.T) {
	const global = `{"providers":{"p":{"models":{"ok":{}}},"q":{"package":"anthropic-messages","models":{"other":{}}}},
		"roles":{"default":"p/ok"},"agents":{"agent":{"model":"p/ok","serviceTier":"flex"}},
		"activeSource":"daily","sources":{"daily":{"failover":[]}}}`
	e, err := loadedGlobal(t, global, nil, `{"roles":{"default":"q/other"}}`)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := e.Agent(AgentDefault)
	if !ok || len(a.Models) != 1 || a.Models[0].Model != "p/ok" || !slices.ContainsFunc(e.Warnings, func(w Warning) bool { return w.Key == "roles.default" && w.Code == WarnUntrustedOverride }) {
		t.Fatalf("selected source bound an incompatible role: %+v, %+v", a, e.Warnings)
	}
}

func TestUntrustedForegroundRoutesNeverSelectAuxiliaries(t *testing.T) {
	const catalog = `"providers":{"p":{"models":{"a":{},"b":{},"c":{}}}}`
	for _, tc := range []struct {
		global, workspace string
		want              AgentModel
		explicit          bool
	}{
		{`"roles":{"default":"p/a","smol":"p/b:low"}`, `"roles":{"default":"p/c","smol":"p/c:high"}`, AgentModel{Model: "p/b", Effort: EffortLow}, true},
		{`"roles":{"default":"p/a:low"}`, `"model":"p/c","failover":["p/b"],"roles":{"smol":"p/c"}`, AgentModel{Model: "p/a", Effort: EffortLow}, false},
		{`"model":"p/b"`, `"model":"p/c"`, AgentModel{Model: "p/b"}, false},
		{`"activeSource":"daily","sources":{"daily":{"model":"p/b"}}`, `"roles":{"smol":"p/c"}`, AgentModel{Model: "p/b"}, false},
		{`"roles":{}`, `"roles":{"default":"p/c"}`, AgentModel{Model: "p/a"}, false},
	} {
		e, err := loadedGlobal(t, `{`+catalog+`,`+tc.global+`}`, nil, `{`+tc.workspace+`}`)
		if err != nil {
			t.Fatal(err)
		}
		if e.Role("smol")[0].Model != "p/c" {
			t.Fatalf("foreground selection dropped: %+v", e.Roles)
		}
		for _, chain := range e.Roles {
			chain[0] = AgentModel{Model: "p/c"}
		}
		got, err := e.AuxiliaryRoute("@smol")
		if err != nil || got != tc.want || e.HasAuxiliaryRole("smol") != tc.explicit {
			t.Errorf("%s + %s: auxiliary model %+v, explicit=%v, err=%v", tc.global, tc.workspace, got, e.HasAuxiliaryRole("smol"), err)
		}
	}
}

func TestAuxiliaryCandidatesUseOnlyExplicitTrustedChains(t *testing.T) {
	const global = `{"providers":{"p":{"models":{"a":{},"b":{},"c":{},"tag:low":{}}}},
		"model":"p/a","failover":["p/c"],"roles":{"smol":["p/b:low","p/tag:low"],"custom":"p/c:auto"}}`
	const workspace = `{"roles":{"smol":["p/c:high","p/a"],"task":"p/c"},"title":{"model":"@task"}}`
	for _, trusted := range []bool{false, true} {
		var trust func(string) []string
		want := []AgentModel{{Model: "p/b", Effort: EffortLow}, {Model: "p/tag:low"}}
		if trusted {
			trust = trustSelf
			want = []AgentModel{{Model: "p/c", Effort: EffortHigh}, {Model: "p/a"}}
		}
		e, err := loadedGlobal(t, global, trust, workspace)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(e.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		got := cfg.AuxiliaryCandidates("@smol")
		if !slices.Equal(got, want) {
			t.Fatalf("trusted=%t: smol=%+v, want %+v", trusted, got, want)
		}
		got[0] = AgentModel{}
		if !slices.Equal(cfg.AuxiliaryCandidates("@smol"), want) {
			t.Fatal("caller mutated the trusted chain")
		}
		if !slices.Equal(cfg.AuxiliaryCandidates("@custom"), []AgentModel{{Model: "p/c", Effort: EffortAuto}}) ||
			!slices.Equal(cfg.AuxiliaryCandidates("p/b"), []AgentModel{{Model: "p/b"}}) {
			t.Fatal("custom role or explicit selector acquired another route")
		}
		if len(cfg.AuxiliaryCandidates("@slow")) != 0 || len(cfg.AuxiliaryCandidates("@default")) != 0 ||
			(len(cfg.AuxiliaryCandidates("@task")) != 0) != trusted {
			t.Fatal("foreground or inherited selection authorized a maintenance request")
		}
	}
}

func TestAuxiliaryRolesDoNotUseUntrustedFallback(t *testing.T) {
	const global = `{"providers":{"p":{"models":{"judge":{"toolCalling":false},"chat":{}}}},"model":"p/judge"}`
	e, err := loadedGlobal(t, global, nil, `{"model":"p/chat","roles":{"smol":"p/chat"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := e.AuxiliaryModel("@smol"); err != nil || m != "" || e.HasAuxiliaryRole("smol") || Enabled(e.Execution.Watchdog.Enabled, true) {
		t.Fatalf("unexpected automatic model or watchdog: %q, %v, %+v", m, err, e.Execution.Watchdog)
	}
}

func TestSharedAgentLocalRouteOverridesForeignModel(t *testing.T) {
	home, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, "lumencortex.yaml"), fmt.Sprintf(`trustedWorkspaces: [%q]
providers:
  p: {models: {a: {}, b: {}}}
agents:
  audit: {model: p/a}
  project: {model: p/a}
`, ws))
	writeFile(t, filepath.Join(ws, "lumencortex.yaml"), "agents: {project: {model: p/b}}\n")
	const foreign = "---\nmodel: vendor/foreign\npolicy: read-only\n---\nReview."
	for id, root := range map[string]string{"audit": home, "other": home, "project": ws} {
		writeFile(t, filepath.Join(root, ".agents", "agents", id+".md"), foreign)
	}
	c, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	for id, want := range map[string]ModelRef{"audit": "p/a", "project": "p/b"} {
		a, ok := e.Agent(id)
		if !ok || !a.Markdown || a.Policy != PolicyReadOnly || a.Instructions != "Review." || len(a.Models) != 1 || a.Models[0].Model != want {
			t.Fatalf("missing or changed shared agent %s: %+v", id, a)
		}
	}
	if _, ok := e.Agent("other"); ok || len(e.Warnings) != 1 || e.Warnings[0].Code != WarnIncompatibleAgent || e.Warnings[0].Key != "agents.other" {
		t.Fatalf("expected only the incompatible sibling to be skipped: %+v", e.Warnings)
	}
}

func TestSharedAgentIncompatibilitiesArePerFile(t *testing.T) {
	home, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, "lumencortex.yml"), fmt.Sprintf("trustedWorkspaces: [%q]\n", ws))
	for _, root := range []string{home, ws} {
		name := "home"
		if root == ws {
			name = "project"
		}
		shared := filepath.Join(root, ".agents", "agents")
		writeFile(t, filepath.Join(shared, "README.md"), "# Not an agent")
		writeFile(t, filepath.Join(shared, "foreign.md"), "---\ntools: [shell]\n---\nPRIVATE")
		writeFile(t, filepath.Join(shared, "unknown.md"), "---\nmodel: vendor/foreign\n---\nPRIVATE")
		writeFile(t, filepath.Join(shared, name+".md"), "---\npolicy: read-only\n---\nValid.")
	}
	c, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	for _, id := range []string{"home", "project"} {
		if a, ok := e.Agent(id); !ok || a.Policy != PolicyReadOnly || a.Instructions != "Valid." {
			t.Errorf("missing valid sibling: %+v", a)
		}
	}
	for _, id := range []string{"README", "foreign", "unknown"} {
		if _, ok := e.Agent(id); ok {
			t.Errorf("incompatible file registered: %s", id)
		}
		for _, root := range []string{home, ws} {
			path := filepath.Join(root, ".agents", "agents", id+".md")
			if !slices.ContainsFunc(e.Warnings, func(w Warning) bool {
				return w.Code == WarnIncompatibleAgent && w.Path == path && !strings.Contains(w.Message, "PRIVATE")
			}) {
				t.Errorf("missing safe warning for %s: %+v", path, e.Warnings)
			}
		}
	}
	writeFile(t, filepath.Join(dir, "agents", "native.md"), "---\ntools: [shell]\n---\nInvalid.")
	if _, err := Load(ws); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "native.md") {
		t.Fatalf("native root must stay strict: %v", err)
	}
}

func TestMarkdownDeletionNeverGrantsAuthorityToJSONRoutes(t *testing.T) {
	_, dir := env(t)
	path := filepath.Join(dir, "agents", "audit.md")
	for _, override := range []string{`{"enabled":true,"model":"p/a"}`, `{"serviceTier":"priority"}`, `{"effort":"low"}`, `{"models":[{"model":"p/a"}]}`, `{"model":"p/a"}`, `{}`} {
		writeFile(t, filepath.Join(dir, FileName), `{"providers":{"p":{"models":{"a":{}}}},"agents":{"audit":`+override+`}}`)
		writeFile(t, path, "---\npolicy: read-only\n---\nAudit only.")
		c, err := Load("")
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := c.Effective().Agent("audit"); !ok || a.Policy != PolicyReadOnly || !a.Markdown {
			t.Fatalf("missing original definition: %+v", a)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		c, err = Load("")
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := c.Effective().Agent("audit"); ok && (a.Policy != PolicyReadOnly || a.Delegation != DelegationNone || a.ForDelegation()) {
			t.Errorf("orphan %s gained authority: %+v", override, a)
		}
	}
}

func TestAgentFrontmatterAndLightOverridePrecedence(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, "lumencortex.yaml"), fmt.Sprintf(`trustedWorkspaces: [%q]
providers: {p: {models: {a: {}, b: {}}}}
agents:
  audit: {model: p/a, enabled: false, effort: high, serviceTier: flex}
  ask: {effort: high}
`, ws))
	writeFile(t, filepath.Join(dir, "agents", "audit.md"), "---\npolicy: full\n---\nGlobal.")
	writeFile(t, filepath.Join(dir, "agents", "other.md"), "---\npolicy: read-only\n---\nGlobal.")
	writeFile(t, filepath.Join(ws, ".lumencortex", "agents", "audit.md"), "---\npolicy: read-only\nmodel: p/b\neffort: medium\nserviceTier: priority\nenabled: true\n---\nProject.")
	writeFile(t, filepath.Join(ws, "lumencortex.yaml"), "agents:\n  audit: {effort: low}\n  ask: {model: p/b}\n  worker: {effort: low}\n  other: {effort: low}\n")
	c, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	a, ok := e.Agent("audit")
	if !ok || a.Source != "workspace" || a.Instructions != "Project." || a.Policy != PolicyReadOnly || a.ServiceTier != "priority" || a.Effort != EffortLow || len(a.Models) != 1 || a.Models[0].Model != "p/b" {
		t.Fatalf("wrong layered definition: %+v", a)
	}
	for id, source := range map[string]string{AgentAsk: "global", AgentWorker: "builtin", "other": "global"} {
		if a, ok := e.Agent(id); !ok || a.Source != source {
			t.Errorf("light override changed %s ownership: %+v", id, a)
		}
	}
}

func TestSelectedProfileLeavesGlobalAgentDraftUnchanged(t *testing.T) {
	_, dir := env(t)
	writeFile(t, filepath.Join(dir, FileName), sourceCatalog)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	g := c.Global().File.Agents
	if !slices.Equal(g[AgentDefault].Models, []AgentModel{{Model: "p/backup"}}) || !slices.Equal(g[AgentReviewer].Models, []AgentModel{{Model: "p/base"}}) {
		t.Fatalf("active source entered editable agent definitions: %+v", g)
	}
}
