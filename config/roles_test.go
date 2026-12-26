package config

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRoleChainFormsAndValidation(t *testing.T) {
	f, err := ParseDocument("lumencortex.yaml", []byte(`roles:
  default: p/m
  review.v2: [p/m:low, p/b:auto]
agents:
  ask: {model: '@review.v2', enabled: false, serviceTier: priority}
`))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"default":"p/m"`, `"review.v2":["p/m:low","p/b:auto"]`, `"model":"@review.v2"`, `"enabled":false`, `"serviceTier":"priority"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
	clone := cloneFile(f)
	clone.Roles["default"][0] = "p/other"
	clone.Agents[AgentAsk].Model[0] = "p/other"
	*clone.Agents[AgentAsk].Enabled = true
	if f.Roles["default"][0] != "p/m" || f.Agents[AgentAsk].Model[0] != "@review.v2" || *f.Agents[AgentAsk].Enabled {
		t.Fatal("editing the draft mutated its source document")
	}
	for _, raw := range []string{
		`{"roles":{"-invalid":"p/m"}}`, `{"roles":{"bad/name":"p/m"}}`,
		`{"roles":{"r":null}}`, `{"roles":{"r":[]}}`, `{"roles":{"r":["p/m",1]}}`,
		`{"roles":{"r":"@default"}}`, `{"roles":{"r":"p/m/x"}}`, `{"roles":{"r":"p/"}}`,
		`{"roles":{"r":"p/:high"}}`, `{"roles":{"r":"p/m :low"}}`,
		`{"roles":{"r":"p/` + strings.Repeat("界", MaxModelKeyBytes/3+1) + `:low"}}`,
		`{"agents":{"ask":{"model":"@+"}}}`, `{"agents":{"ask":{"model":["@slow"]}}}`,
		`{"agents":{"ask":{"model":"@slow","models":[{"model":"p/m"}]}}}`,
	} {
		if _, err := Parse([]byte(raw)); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("accepted malformed route %s: %v", raw, err)
		}
	}
}

func TestRoleResolutionInheritanceAndColonKeys(t *testing.T) {
	const global = `{
		"providers":{"p":{"models":{"a":{},"b":{},"a:low":{},"b:7b":{}}}},
		"roles":{"default":["p/a:high","p/b:low"],"plan":"p/a:low","smol":"p/b:7b:medium","slow":"p/a:auto","my.route":"p/b:7b"},
		"agents":{"security-reviewer":{"enabled":true},"thread-historian":{"enabled":true},"helper":{"model":"@my.route"},"direct":{"model":["p/b:max","p/a:none"]}}
	}`
	e, err := loadedGlobal(t, global, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	base := []AgentModel{{Model: "p/a", Effort: EffortHigh}, {Model: "p/b", Effort: EffortLow}}
	smol := []AgentModel{{Model: "p/b:7b", Effort: EffortMedium}}
	slow := []AgentModel{{Model: "p/a", Effort: EffortAuto}}
	if e.Model != "p/a" || !slices.Equal(e.Failover, []ModelRef{"p/b"}) || !slices.Equal(e.Role("@task"), base) || !slices.Equal(e.Role("missing"), base) {
		t.Fatalf("default mapping: %s %v %v", e.Model, e.Failover, e.Roles)
	}
	e.Role("task")[0].Effort = EffortNone
	for id, want := range map[string][]AgentModel{
		AgentDefault: base, AgentAsk: {{Model: "p/a:low"}}, AgentWorker: base, AgentExplore: smol,
		"reviewer": slow, "security-reviewer": slow, "sonic": smol, "thread-historian": smol,
		"helper": {{Model: "p/b:7b"}}, "direct": {{Model: "p/b", Effort: EffortMax}, {Model: "p/a", Effort: EffortNone}},
	} {
		a, ok := e.Agent(id)
		if !ok || !slices.Equal(a.Models, want) || a.Digest != agentDigest(a) {
			t.Errorf("agent %q: got %+v, want %+v", id, a, want)
		}
	}
}

func TestRoleCatalogSelectionAndTrust(t *testing.T) {
	const global = `{"providers":{"p":{"models":{"a":{"toolCalling":false},"b":{},"c":{}}}},"roles":{"task":"p/b"}}`
	const ws = `{"providers":{"w":{"models":{"m":{}}}},"roles":{"task":"w/m","smol":"p/c:low"},"agents":{"ask":{"serviceTier":"priority"},"agent":{"model":"w/m"}}}`
	for _, trusted := range []bool{false, true} {
		var trust func(string) []string
		if trusted {
			trust = trustSelf
		}
		e, err := loadedGlobal(t, global, trust, ws)
		if err != nil {
			t.Fatal(err)
		}
		if e.Model != "p/b" || !slices.Equal(e.Role("smol"), []AgentModel{{Model: "p/c", Effort: EffortLow}}) {
			t.Fatalf("fallback or allowed workspace route lost: %v", e.Roles)
		}
		ask, _ := e.Agent(AgentAsk)
		main, _ := e.Agent(AgentDefault)
		worker, _ := e.Agent(AgentWorker)
		if trusted {
			if ask.ServiceTier != "priority" || main.Models[0].Model != "w/m" || worker.Models[0].Model != "w/m" {
				t.Fatalf("trusted overrides missing: %+v", e.Agents)
			}
		} else {
			if ask.ServiceTier != "" || main.Models[0].Model != "p/b" || worker.Models[0].Model != "p/b" {
				t.Fatalf("untrusted override applied: %+v", e.Agents)
			}
			for _, key := range []string{"agents.ask", "agents.agent", "roles.task"} {
				if !slices.ContainsFunc(e.Warnings, func(w Warning) bool { return w.Key == key && errors.Is(w.Err, ErrUntrustedOverride) }) {
					t.Errorf("missing warning for %s: %+v", key, e.Warnings)
				}
			}
		}
	}
}

func TestRoleAbsentAndMixedLegacyWorkspace(t *testing.T) {
	const providers = `"providers":{"p":{"models":{"a":{"toolCalling":false},"b":{},"c":{}}}}`
	e, err := loadedGlobal(t, `{`+providers+`}`, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if e.Model != "p/b" || !slices.Equal(e.Role("default"), []AgentModel{{Model: "p/b"}}) {
		t.Fatalf("did not select first tool-capable model: %v", e.Roles)
	}
	e, err = loadedGlobal(t, `{`+providers+`,"roles":{"default":["p/b:high","p/c:low"]}}`, nil, `{"model":"p/c","failover":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if e.Model != "p/c" || !slices.Equal(e.Role("default"), []AgentModel{{Model: "p/c"}}) || e.Failover == nil || len(e.Failover) != 0 {
		t.Fatalf("legacy workspace override lost: %v", e.Roles)
	}
}

func TestLegacyCatalogKeepsOldChildInheritanceAndRoutesNewSpecialists(t *testing.T) {
	e, err := loadedGlobal(t, withAgents(`{
		"agent":{"models":[{"model":"deepseek/coder"}]},
		"security-reviewer":{"enabled":true},"worker":{"model":"@task"}
	}`), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := e.Agent(AgentExplore); a.Models != nil {
		t.Fatalf("legacy explore no longer inherits its parent: %+v", a)
	}
	for _, id := range []string{AgentReviewer, AgentSonic, AgentSecurityReviewer, AgentWorker} {
		a, ok := e.Agent(id)
		if !ok || !slices.Equal(a.Models, []AgentModel{{Model: "deepseek/chat"}, {Model: "openrouter/sonnet"}}) {
			t.Fatalf("%s should inherit the legacy default, not the parent override: %+v", id, a)
		}
	}
}

func TestRoleLegacySelectionAndExplicitAgentOverrides(t *testing.T) {
	_, dir := env(t)
	path := filepath.Join(dir, FileName)
	writeFile(t, path, sourceCatalog)
	c, err := LoadSource("", "explicit")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	a, _ := e.Agent(AgentDefault)
	if !slices.Equal(e.Role("default"), []AgentModel{{Model: "p/other"}}) || !slices.Equal(a.Models, []AgentModel{{Model: "p/base", Effort: EffortAuto}}) {
		t.Fatalf("selected routes changed: %v %+v", e.Roles, a)
	}
	writeFile(t, path, `{"providers":{"p":{"models":{"a":{},"b":{}}}},"roles":{"default":["p/a:low","p/b:high"],"smol":"p/b"},
		"agents":{"agent":{"model":"@smol"}},"activeSource":"s","sources":{"s":{"failover":[],"agentModels":{"explore":[],"agent":["p/b"]}}}}`)
	c, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	e = c.Effective()
	a, _ = e.Agent(AgentDefault)
	explore, _ := e.Agent(AgentExplore)
	if !slices.Equal(e.Role("default"), []AgentModel{{Model: "p/a", Effort: EffortLow}}) || !slices.Equal(a.Models, []AgentModel{{Model: "p/b"}}) || explore.Models == nil || len(explore.Models) != 0 {
		t.Fatalf("source overrides lost: %v %+v", e.Roles, e.Agents)
	}
}

func TestRoleErrorsAndPrimaryServiceTier(t *testing.T) {
	_, dir := env(t)
	path := filepath.Join(dir, FileName)
	const base = `{"providers":{"p":{"models":{"a":{},"b":{"toolCalling":false}}},"q":{"package":"anthropic-messages","models":{"c":{}}}},`
	for _, tc := range []struct{ fields, hint string }{
		{`"roles":{"custom":"p/missing"}`, "roles.custom"},
		{`"roles":{"slow":"p/a:huge"}`, "unknown effort"},
		{`"roles":{"slow":["p/a:low","p/a:high"]}`, "twice"},
		{`"roles":{"default":"p/b"}`, "does not call tools"},
		{`"agents":{"ask":{"model":"p/missing"}}`, "agents.ask.model"},
		{`"agents":{"ask":{"model":"q/c","serviceTier":"flex"}}`, "agents.ask.serviceTier"},
		{`"roles":{"default":"q/c"},"agents":{"ask":{"serviceTier":"scale"}}`, "agents.ask.serviceTier"},
	} {
		writeFile(t, path, base+tc.fields+`}`)
		if _, err := Load(""); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), tc.hint) {
			t.Errorf("%s: expected %s, got %v", tc.fields, tc.hint, err)
		}
	}
	writeFile(t, path, base+`"roles":{"default":["p/a","q/c"]},"agents":{"agent":{"serviceTier":"flex"}}}`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Effective().Agent(AgentDefault)
	if a.ServiceTier != "flex" || len(a.Models) != 2 {
		t.Fatalf("cross-protocol fallback removed: %+v", a)
	}
}
