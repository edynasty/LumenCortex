package config

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sourceCatalog = `{
	"model":"p/base", "failover":["p/backup"], "effort":{"default":"medium","subagentMax":"high","auto":{"model":"p/judge"}},
	"providers":{"p":{"models":{"base":{},"backup":{},"other":{},"judge":{"toolCalling":false}}}},
	"agents":{"agent":{"models":[{"model":"p/backup"}]},"reviewer":{"use":"delegation","policy":"read-only","description":"Reviews changes","models":[{"model":"p/base"}]}},
	"activeSource":"daily",
	"sources":{
		"daily":{"name":"Daily","description":"Working profile","model":"p/other","failover":["p/base"],"effort":"auto","agentModels":{"reviewer":["p/other",{"model":"p/backup","effort":"low"}]}},
		"inherit":{"model":"p/backup"},
		"clear":{"failover":[],"agentModels":{"reviewer":[]}},
		"explicit":{"model":"p/other","failover":[],"agentModels":{"agent":[{"model":"p/base","effort":"auto"}]}},
		"base":{}
	}
}`

func TestLoadSourceDoesNotStackProfiles(t *testing.T) {
	_, dir := env(t)
	path := filepath.Join(dir, FileName)
	f, err := Parse([]byte(sourceCatalog))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(path, f, ""); err != nil {
		t.Fatal(err)
	}
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	main, _ := e.Agent(AgentDefault)
	reviewer, _ := e.Agent("reviewer")
	if e.ActiveSource != "daily" || e.Model != "p/other" || !slices.Equal(e.Failover, []ModelRef{"p/base"}) || e.EffortDefault != EffortAuto || e.Auto == nil || e.Auto.Model != "p/judge" || e.SubagentMax != EffortHigh || main.Models != nil {
		t.Fatalf("default profile: %+v", e)
	}
	if !reviewer.SpawnEligible() || !slices.Equal(reviewer.Models, []AgentModel{{Model: "p/other"}, {Model: "p/backup", Effort: EffortLow}}) || reviewer.Digest != agentDigest(reviewer) {
		t.Fatalf("reviewer route or authority: %+v", reviewer)
	}
	// Neither editable documents nor picker data may mutate the selected route.
	e.Sources["daily"].AgentModels["reviewer"][0].Model = "p/base"
	e.Failover[0] = "p/other"
	g := c.Global().File
	g.Sources["daily"].Failover[0] = "p/other"
	delete(g.Sources["daily"].AgentModels, "reviewer")
	again := c.Effective()
	if again.Sources["daily"].AgentModels["reviewer"][0].Model != "p/other" || again.Failover[0] != "p/base" || c.Global().File.Sources["daily"].Failover[0] != "p/base" {
		t.Fatal("a returned profile aliases the loaded configuration")
	}
	for _, tc := range []struct {
		id             string
		model          ModelRef
		failover       []ModelRef
		main, reviewer []AgentModel
	}{
		{"inherit", "p/backup", []ModelRef{"p/backup"}, nil, []AgentModel{{Model: "p/base"}}},
		{"clear", "p/base", []ModelRef{}, nil, []AgentModel{}},
		{"explicit", "p/other", []ModelRef{}, []AgentModel{{Model: "p/base", Effort: EffortAuto}}, []AgentModel{{Model: "p/base"}}},
		{"base", "p/base", []ModelRef{"p/backup"}, []AgentModel{{Model: "p/backup"}}, []AgentModel{{Model: "p/base"}}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			c, err := LoadSource("", tc.id)
			if err != nil {
				t.Fatal(err)
			}
			e := c.Effective()
			main, _ := e.Agent(AgentDefault)
			reviewer, _ := e.Agent("reviewer")
			if e.ActiveSource != tc.id || e.Model != tc.model || e.EffortDefault != EffortMedium || e.Failover == nil || !slices.Equal(e.Failover, tc.failover) || !slices.Equal(main.Models, tc.main) || !slices.Equal(reviewer.Models, tc.reviewer) || main.Digest != agentDigest(main) || reviewer.Digest != agentDigest(reviewer) {
				t.Fatalf("route inherited another profile: %+v", e)
			}
			if g := c.Global().File; g.ActiveSource != "daily" || g.Sources["clear"].Failover == nil || g.Sources["inherit"].Failover != nil || g.Sources["clear"].AgentModels["reviewer"] == nil {
				t.Fatal("save or session selection changed the underlying profile documents")
			}
		})
	}
	if _, err := LoadSource("", "missing"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("missing selection: %v", err)
	}
}

func TestSourceWorkspaceTrust(t *testing.T) {
	const ws = `{"activeSource":"local","sources":{"daily":{"failover":[],"effort":"high"},"local":{"model":"w/new","agentModels":{"explore":["p/base"]}}},"providers":{"w":{"models":{"new":{}}}}}`
	e, err := loadedGlobal(t, sourceCatalog, nil, ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := e.Sources["local"]; exists || e.ActiveSource != "daily" || e.Model != "p/other" || e.EffortDefault != EffortAuto || !slices.Equal(e.Failover, []ModelRef{"p/base"}) {
		t.Fatalf("untrusted source used: %+v", e)
	}
	for _, key := range []string{"sources.daily", "sources.local", "activeSource"} {
		if !slices.ContainsFunc(e.Warnings, func(w Warning) bool { return w.Key == key && errors.Is(w.Err, ErrUntrustedOverride) }) {
			t.Errorf("missing trust warning for %s: %+v", key, e.Warnings)
		}
	}
	e, err = loadedGlobal(t, sourceCatalog, trustSelf, ws)
	if err != nil {
		t.Fatal(err)
	}
	daily := e.Sources["daily"]
	explore, _ := e.Agent(AgentExplore)
	if e.ActiveSource != "local" || e.Model != "w/new" || !slices.Equal(explore.Models, []AgentModel{{Model: "p/base"}}) || daily.Effort != EffortHigh || daily.Failover == nil || len(daily.Failover) != 0 || daily.Name != "Daily" || daily.Model != "p/other" || len(daily.AgentModels["reviewer"]) != 2 {
		t.Fatalf("trusted source merge: %+v", e)
	}
}

func TestSourceKeepsDisabledAgentRouteWithoutEnablingIt(t *testing.T) {
	global := strings.Replace(sourceCatalog, `"reviewer":{"use"`, `"reviewer":{"enabled":false,"use"`, 1)
	e, err := loadedGlobal(t, global, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Agent(AgentReviewer); ok || !slices.Equal(e.Sources["daily"].AgentModels[AgentReviewer], []AgentModel{
		{Model: "p/other"}, {Model: "p/backup", Effort: EffortLow},
	}) {
		t.Fatalf("profile enabled a disabled agent or dropped its saved route: %+v", e.Sources)
	}
	bad := strings.Replace(global, `"reviewer":["p/other"`, `"reviewer":["p/missing"`, 1)
	if _, err := loadedGlobal(t, bad, nil, ""); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("disabled agent route not validated: %v", err)
	}
}

func TestSourcesRejectInvalidRoutesEvenWhenInactive(t *testing.T) {
	for _, tc := range []struct {
		doc, part    string
		unknownModel bool
	}{
		{`{"activeSource":"missing"}`, "activeSource", false},
		{`{"sources":{"bad":{"model":"p/missing"}}}`, "sources.bad.model", true},
		{`{"sources":{"bad":{"model":"p/judge"}}}`, "does not call tools", false},
		{`{"sources":{"bad":{"failover":["p/base","p/missing"]}}}`, "sources.bad.failover", true},
		{`{"sources":{"bad":{"agentModels":{"worker":["p/base","p/missing"]}}}}`, "sources.bad.agentModels.worker", true},
		{`{"sources":{"bad":{"agentModels":{"missing":["p/base"]}}}}`, "unknown agent", false},
		{`{"sources":{"bad":{"agentModels":{"agent":["p/judge"]}}}}`, "does not call tools", false},
	} {
		_, err := loadedGlobal(t, sourceCatalog, trustSelf, tc.doc)
		if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), tc.part) || errors.Is(err, ErrUnknownModel) != tc.unknownModel {
			t.Errorf("%s: %v", tc.doc, err)
		}
	}
}

func TestSourcesSchemaAndByteBounds(t *testing.T) {
	for _, raw := range []string{
		`{"activeSource":""}`, `{"sources":{"bad/id":{}}}`, `{"sources":{"a":{"apiKey":"no"}}}`, `{"sources":{"a":{"effort":"extreme"}}}`,
		`{"sources":{"a":{"model":"a/b/c"}}}`, `{"sources":{"a":{"failover":["a/b","a/b"]}}}`,
		`{"sources":{"a":{"agentModels":{"worker":["a/b",{"model":"a/b","effort":"low"}]}}}}`,
		`{"sources":{"a":{"agentModels":{"worker":[{"model":"a/b","instructions":"x"}]}}}}`,
		`{"sources":{"a":{"agentModels":{"worker":["noslash"]}}}}`,
	} {
		if _, err := Parse([]byte(raw)); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("accepted %s: %v", raw, err)
		}
	}
	long := ModelRef("p/" + strings.Repeat("é", MaxModelKeyBytes/2+1))
	for _, s := range []Source{{Model: long}, {Failover: []ModelRef{long}}, {AgentModels: map[string][]AgentModel{"agent": {{Model: long}}}}} {
		f := File{Sources: map[string]Source{"x": s}}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(raw); !errors.Is(err, ErrInvalidConfig) || !errors.Is(Validate(f), ErrInvalidConfig) {
			t.Errorf("accepted overlong model key in %s", raw)
		}
	}
}
