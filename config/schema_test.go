package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// S2: every reference example is valid and every bad case fails at the reference keyword and path.
func TestSchemaValidFixtures(t *testing.T) {
	files, _ := filepath.Glob("testdata/valid/*.json")
	if len(files) != 6 {
		t.Fatalf("valid fixtures=%v", files)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := Parse(raw)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		// The typed document must carry everything the file says: re-encoding it validates and
		// equals the original structurally.
		if err := Validate(parsed); err != nil {
			t.Errorf("%s: typed document invalid: %v", f, err)
		}
		again, err := json.Marshal(parsed)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(t, raw, again) {
			t.Errorf("%s: typed round trip lost data\n got %s", f, again)
		}
	}
}

func TestGlobalDisabledToolsAreDenyOnly(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(dir, "lumencortex.yml"), "disabledTools: [write_file, shell, bash]\ntrustedWorkspaces: ['"+strings.ReplaceAll(ws, "'", "''")+"']\n")
	writeFile(t, filepath.Join(ws, FileName), `{"disabledTools":[]}`)
	cfg, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	eff := cfg.Effective()
	want := []string{"bash", "write_file"}
	if !eff.Trusted || !slices.Equal(eff.DisabledTools, want) || !slices.ContainsFunc(eff.Warnings, func(w Warning) bool {
		return w.Code == WarnGlobalOnly && w.Key == "disabledTools"
	}) {
		t.Fatalf("workspace affected global policy: %v, warnings=%v", eff.DisabledTools, eff.Warnings)
	}
	eff.DisabledTools[0] = "changed"
	cfg.Global().File.DisabledTools[1] = "changed"
	if !slices.Equal(cfg.Effective().DisabledTools, want) {
		t.Fatal("editing a returned document changed the active denylist")
	}
	if _, err := Parse([]byte(`{"disabledTools":["bad tool"]}`)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("invalid tool id accepted: %v", err)
	}
}

func TestGlobalHarnessSettingsRemainLocal(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	path := filepath.Join(dir, "lumencortex.yaml")
	writeFile(t, path, `trustedWorkspaces: [`+quote(ws)+`]
harnesses:
  omp: {args: [acp, --literal], mcpServers: [docs]}
  agy: {args: []}
`)
	writeFile(t, filepath.Join(ws, FileName), `{"harnesses":{"omp":{"args":["--login"],"mcpServers":["project"]}}}`)
	cfg, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	eff := cfg.Effective()
	if !eff.Trusted || !slices.ContainsFunc(eff.Warnings, func(w Warning) bool {
		return w.Code == WarnGlobalOnly && w.Key == "harnesses"
	}) {
		t.Fatal("trusted workspace harness overrides must be ignored with a warning")
	}
	raw, err := json.Marshal(eff)
	if err != nil || bytes.Contains(raw, []byte("--literal")) {
		t.Fatal("effective config exposed local launch instructions")
	}
	eff.Harnesses["omp"].Args[0] = "changed"
	cfg.Global().File.Harnesses["omp"].MCPServers[0] = "changed"
	if h := cfg.Effective().Harnesses["omp"]; !slices.Equal(h.Args, []string{"acp", "--literal"}) || !slices.Equal(h.MCPServers, []string{"docs"}) {
		t.Fatal("workspace settings or a returned copy altered the launch policy")
	}
	doc := cfg.Global()
	if _, err := Save(path, doc.File, doc.Digest); err != nil {
		t.Fatal(err)
	}
	saved, err := ReadDocument(path)
	if err != nil || saved.File.Harnesses["agy"].Args == nil {
		t.Fatalf("explicit empty argv did not survive an edit: %v", err)
	}
}

func TestHarnessSettingsRejectUnsafeLaunchInstructions(t *testing.T) {
	for _, spec := range []string{
		`{"other":{}}`, `{"omp":{"path":"./private-marker"}}`, `{"agy":{"env":{}}}`,
		`{"omp":{"args":["--api-key","private-marker"]}}`, `{"omp":{"args":["{secret:private-marker}"]}}`,
		`{"agy":{"args":["private-marker\u0000"]}}`, `{"agy":{"mcpServers":["bad id"]}}`,
		`{"omp":{"mcpServers":["docs","docs"]}}`,
	} {
		_, err := Parse([]byte(`{"harnesses":` + spec + `}`))
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "private-marker") {
			t.Errorf("invalid harness configuration was accepted or echoed: %v", err)
		}
	}
}

func TestSchemaInvalidFixtures(t *testing.T) {
	// Keyword and JSON pointer of the violation, as in the reference validate.mjs expectations.
	// For propertyNames the pattern failure sits at the offending property (ajv reports its parent
	// plus a propertyNames error; this validator reports the property).
	want := map[string][2]string{
		"literal-api-key":             {"pattern", "/providers/p/settings/apiKey"},
		"secret-ref-bad-shape":        {"pattern", "/providers/p/settings/apiKey"},
		"model-ref-no-slash":          {"pattern", "/model"},
		"unknown-root-key":            {"additionalProperties", ""},
		"baseurl-camelcase":           {"additionalProperties", "/providers/p/settings"},
		"check-test-without-command":  {"required", "/checks/unit"},
		"effort-unknown":              {"enum", "/effort/default"},
		"provider-id-with-slash":      {"pattern", "/providers/a~1b"},
		"failover-duplicate":          {"uniqueItems", "/failover"},
		"header-non-string":           {"type", "/providers/p/settings/headers/X-Retries"},
		"nested-model-key-with-slash": {"pattern", "/providers/p/models/org~1model"},
		"escalation-without-default":  {"additionalProperties", "/effort"},
		"escalation-incomplete":       {"additionalProperties", "/effort"},
		"package-unknown":             {"enum", "/providers/p/package"},
		"auto-max-unknown":            {"enum", "/effort/auto/max"},
		"auto-timeout-out-of-range":   {"maximum", "/effort/auto/timeoutSeconds"},
		"auto-model-no-slash":         {"pattern", "/effort/auto/model"},
		"agent-id-pattern":            {"pattern", "/agents/Bad_ID"},
		"agent-models-empty":          {"minItems", "/agents/x/models"},
		"agent-use-unknown":           {"enum", "/agents/x/use"},
		"agent-unknown-field":         {"additionalProperties", "/agents/x"},
	}
	files, _ := filepath.Glob("testdata/invalid/*.json")
	if len(files) != len(want) {
		t.Fatalf("invalid fixtures=%d want %d", len(files), len(want))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		exp, ok := want[name]
		if !ok {
			t.Errorf("%s: no expectation", name)
			continue
		}
		raw, _ := os.ReadFile(f)
		_, err := Parse(raw)
		if !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: err=%v want ErrInvalidConfig", name, err)
			continue
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: not a ValidationError: %v", name, err)
			continue
		}
		found := false
		for _, v := range ve.Violations {
			if v.Keyword == exp[0] && v.Path == exp[1] {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: want %s at %q, got %+v", name, exp[0], exp[1], ve.Violations)
		}
	}
}

// Unknown keys are errors at every object level, not only the root.
func TestUnknownKeysRejectedAtEveryLevel(t *testing.T) {
	cases := map[string]string{
		"root":        `{"models": {}}`,
		"effort":      `{"effort": {"default": "low", "extra": 1}}`,
		"effort-auto": `{"effort": {"auto": {"model": "a/b", "budget": 1}}}`,
		"escalation":  `{"effort": {"default": "low", "escalation": {"sameFailure": 1, "noProgressSteps": 1, "max": "high"}}}`,
		"provider":    `{"providers": {"p": {"endpoint": "https://x"}}}`,
		"settings":    `{"providers": {"p": {"settings": {"apikey": "{env:K}"}}}}`,
		"model":       `{"providers": {"p": {"models": {"m": {"id": "x"}}}}}`,
		"limit":       `{"providers": {"p": {"models": {"m": {"limit": {"window": 1}}}}}}`,
		"reasoning":   `{"providers": {"p": {"models": {"m": {"reasoning": {"mode": "x"}}}}}}`,
		"modalities":  `{"providers": {"p": {"models": {"m": {"modalities": {"output": ["text"]}}}}}}`,
		"check":       `{"checks": {"c": {"kind": "test", "command": "x", "cwd": "."}}}`,
		"trailing":    `{} {}`,
		"not-object":  `[]`,
		"empty":       ``,
		"bad-package": `{"providers": {"p": {"package": "anthropic"}}}`,
	}
	for name, doc := range cases {
		if _, err := Parse([]byte(doc)); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: err=%v want ErrInvalidConfig", name, err)
		}
	}
}

// Go-side and schema-side validation enforce the same constraints: whatever Validate (typed, used
// by Save) accepts, Parse (schema on bytes) accepts, and vice versa, for the security-relevant
// fields.
func TestGoValidationMatchesSchema(t *testing.T) {
	bad := []File{
		{Providers: map[string]Provider{"p": {Settings: &ProviderSettings{APIKey: "sk-live-123"}}}},
		{Providers: map[string]Provider{"p": {Settings: &ProviderSettings{APIKey: "{env:MY-KEY}"}}}},
		{Providers: map[string]Provider{"p": {Settings: &ProviderSettings{APIKey: "$OPENAI_API_KEY"}}}},
		{Providers: map[string]Provider{"p": {Settings: &ProviderSettings{BaseURL: "api.example.com/v1"}}}},
		{Providers: map[string]Provider{"p": {Settings: &ProviderSettings{Endpoint: "file:///etc/passwd"}}}},
		{Providers: map[string]Provider{"a/b": {}}},
		{Providers: map[string]Provider{"my provider": {}}},
		{Model: "a/b/c"},
		{Model: "noslash"},
		{Failover: []ModelRef{"a/b", "a/b"}},
		{TrustedWorkspaces: []string{"relative/path"}},
		{Checks: map[string]Check{"c": {Kind: CheckTest}}},
		{Checks: map[string]Check{"C": {Kind: CheckTest, Command: "x"}}},
		{Effort: &EffortPolicy{Default: "extreme"}},
		{Effort: &EffortPolicy{Auto: &AutoEffort{Max: "ultra"}}},
		{Effort: &EffortPolicy{Auto: &AutoEffort{TimeoutSeconds: 61}}},
		{Effort: &EffortPolicy{Auto: &AutoEffort{Model: "noslash"}}},
	}
	for i, f := range bad {
		verr := Validate(f)
		raw, _ := json.Marshal(f)
		_, perr := Parse(raw)
		if !errors.Is(verr, ErrInvalidConfig) || !errors.Is(perr, ErrInvalidConfig) {
			t.Errorf("case %d (%s): Validate=%v Parse=%v", i, raw, verr, perr)
		}
	}
}

// A validation error never repeats a value from the document: a literal key must not reach a log.
func TestValidationErrorsDoNotLeakValues(t *testing.T) {
	const secret = "sk-live-SUPERSECRET-123"
	docs := []string{
		`{"providers":{"p":{"settings":{"apiKey":"` + secret + `"}}}}`,
		`{"providers":{"p":{"settings":{"headers":{"Authorization":42},"apiKey":"` + secret + `"}}}}`,
		`{"providers":{"p":{"settings":{"apiKey":"` + secret + `"}}},"x`,
		`{"providers":{"p":{"settings":{"timeoutSeconds":"` + secret + `"}}}}`,
	}
	for _, d := range docs {
		_, err := Parse([]byte(d))
		if err == nil {
			t.Fatalf("accepted %s", d)
		}
		if strings.Contains(err.Error(), "SUPERSECRET") {
			t.Errorf("error leaks the value: %v", err)
		}
	}
}

func TestParseToleratesBOM(t *testing.T) {
	f, err := Parse(append([]byte("\xef\xbb\xbf"), `{"model":"a/b"}`...))
	if err != nil || f.Model != "a/b" {
		t.Fatalf("model=%q err=%v", f.Model, err)
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	xa, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xa, yb)
}
