package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

func TestACPExposureRequiresTrustAndHonorsEitherOptOut(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	for _, tc := range []struct {
		global, local string
		want          bool
	}{
		{`{}`, `{"acp":{"exposeHarnesses":true}}`, false},
		{`{"trustedWorkspaces":[` + quote(ws) + `]}`, `{}`, true},
		{`{"trustedWorkspaces":[` + quote(ws) + `]}`, `{"acp":{"exposeHarnesses":false}}`, false},
		{`{"trustedWorkspaces":[` + quote(ws) + `],"acp":{"exposeHarnesses":false}}`, `{"acp":{"exposeHarnesses":true}}`, false},
	} {
		writeFile(t, filepath.Join(dir, FileName), tc.global)
		writeFile(t, filepath.Join(ws, FileName), tc.local)
		cfg, err := Load(ws)
		if err != nil || cfg.Effective().ExposesHarnesses() != tc.want {
			t.Fatalf("global=%s local=%s want exposure %t: %v", tc.global, tc.local, tc.want, err)
		}
		if flag := cfg.Effective().ACP.ExposeHarnesses; flag != nil {
			*flag = true
			if cfg.Effective().ExposesHarnesses() != tc.want {
				t.Fatal("caller changed exposure on another snapshot")
			}
		}
	}
	if _, err := Parse([]byte(`{"acp":{"exposeHarnesses":"false"}}`)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal("non-boolean opt-out accepted")
	}
	reg := Effective{Harnesses: map[string]Harness{"lcx": {}, "omp": {Path: filepath.Join(ws, "LCX.exe")}}}.HarnessRegistry()
	for _, id := range []string{"lcx", "omp"} {
		if _, ok := reg[id]; ok {
			t.Fatalf("recursive registry entry %s", id)
		}
	}
}

func TestGlobalHarnessSettingsRemainLocal(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	path := filepath.Join(dir, "lumencortex.yaml")
	custom := filepath.Join(dir, "private-agent")
	writeFile(t, path, `trustedWorkspaces: [`+quote(ws)+`]
harnesses:
  omp: {args: [acp, --literal], mcpServers: [docs], envPassthrough: [MY_REGION]}
  agy: {args: []}
  custom-1: {path: `+quote(custom)+`, label: 自定义, loginCommand: private-agent auth login, authMethod: oauth-device}
`)
	writeFile(t, filepath.Join(ws, FileName), `{"harnesses":{"omp":{"args":["--login"],"mcpServers":["project"],"envPassthrough":["PROJECT"]},"custom-1":{"path":`+quote(ws)+`,"loginCommand":"project login"},"project":{"path":`+quote(ws)+`}}}`)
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
	if err != nil || bytes.Contains(raw, []byte("--literal")) || bytes.Contains(raw, []byte("private-agent")) || bytes.Contains(raw, []byte("MY_REGION")) {
		t.Fatal("effective config exposed local launch instructions")
	}
	registry := eff.HarnessRegistry()
	if len(registry) != 4 || registry["agy"].Args == nil || len(registry["agy"].Args) != 0 {
		t.Fatal("workspace registered another agent or explicit empty argv was lost")
	}
	if h := registry["custom-1"]; h.Label != "自定义" || h.Path != custom || h.LoginCommand != "private-agent auth login" || h.AuthMethod != "oauth-device" || !slices.Equal(h.Args, []string{"acp"}) {
		t.Fatal("custom agent did not retain its global settings and default argv")
	}
	for id, want := range map[string][2]string{"omp": {"OMP", "omp login"}, "agy": {"Antigravity", "agy acp --login"}, "opencode": {"OpenCode", "opencode auth login"}} {
		if h := registry[id]; h.Label != want[0] || h.LoginCommand != want[1] {
			t.Errorf("%s lost default display or login settings", id)
		}
	}
	registry["omp"].EnvPassthrough[0] = "changed"
	registry["omp"].Args[0] = "changed"
	registry["omp"].MCPServers[0] = "changed"
	if h := eff.Harnesses["omp"]; h.EnvPassthrough[0] != "MY_REGION" || h.Args[0] != "acp" || h.MCPServers[0] != "docs" {
		t.Fatal("registry aliased the source configuration")
	}
	eff.Harnesses["omp"].Args[0] = "changed"
	eff.Harnesses["omp"].EnvPassthrough[0] = "changed"
	cfg.Global().File.Harnesses["omp"].MCPServers[0] = "changed"
	if h := cfg.Effective().Harnesses["omp"]; !slices.Equal(h.Args, []string{"acp", "--literal"}) || !slices.Equal(h.MCPServers, []string{"docs"}) || !slices.Equal(h.EnvPassthrough, []string{"MY_REGION"}) {
		t.Fatal("workspace settings or a returned copy altered the launch policy")
	}
	doc := cfg.Global()
	if _, err := Save(path, doc.File, doc.Digest); err != nil {
		t.Fatal(err)
	}
	saved, err := ReadDocument(path)
	if err != nil || saved.File.Harnesses["agy"].Args == nil || saved.File.Harnesses["custom-1"].AuthMethod != "oauth-device" || !slices.Equal(saved.File.Harnesses["omp"].EnvPassthrough, []string{"MY_REGION"}) {
		t.Fatalf("private settings or explicit empty argv did not survive an edit: %v", err)
	}
}

func TestHarnessSettingsRejectUnsafeLaunchInstructions(t *testing.T) {
	for _, spec := range []string{
		`{"other":{}}`, `{"omp":{"path":"./private-marker"}}`, `{"agy":{"env":{}}}`,
		`{"omp":{"args":["--api-key","private-marker"]}}`, `{"omp":{"args":["{secret:private-marker}"]}}`,
		`{"agy":{"args":["private-marker\u0000"]}}`, `{"agy":{"mcpServers":["bad id"]}}`,
		`{"omp":{"mcpServers":["docs","docs"]}}`,
		`{"opencode":{"label":" "}}`, `{"omp":{"label":"a\u202eb"}}`, `{"agy":{"authMethod":"oauth\tdevice"}}`,
		`{"omp":{"label":"Bearer private-marker"}}`, `{"agy":{"authMethod":"{secret:private-marker}"}}`,
		`{"omp":{"loginCommand":"cmd; private-marker"}}`, `{"agy":{"loginCommand":"a $(private-marker)"}}`,
		"{\"omp\":{\"loginCommand\":\"a `private-marker`\"}}", `{"omp":{"loginCommand":"tool\nprivate-marker"}}`,
		`{"omp":{"loginCommand":"tool auth login --token private-marker"}}`, `{"agy":{"loginCommand":"tool login sk-private-marker"}}`,
		`{"agy":{"envPassthrough":["VAR=private-marker"]}}`, `{"omp":{"envPassthrough":["ZONE","ZONE"]}}`,
		`{"agy":{"args":["\u001bprivate-marker"]}}`, `{"opencode":{"loginCommand":"a $HOME"}}`,
	} {
		_, err := Parse([]byte(`{"harnesses":` + spec + `}`))
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "private-marker") {
			t.Errorf("invalid harness configuration was accepted or echoed: %v", err)
		}
	}
}

func TestHarnessRegistryBoundsAndEnvironmentPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-installed")
	for _, id := range []string{"", "lcx", "Upper", "-prefix", "0bad", "a_b", "a/b", "a\n", "é", strings.Repeat("a", 65)} {
		if ValidExternalHarnessID(id) || !errors.Is(ValidateYAML(File{Harnesses: map[string]Harness{id: {Path: path}}}), ErrInvalidConfig) {
			t.Errorf("invalid external ID %q accepted", id)
		}
	}
	for _, name := range []string{"PATH", "BASH_ENV", "ZDOTDIR", "NODE_OPTIONS", "PYTHONPATH", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "GIT_SSH_COMMAND", "LCX_INTERNAL", "__lcx_daemon", "OPENAI_API_KEY", "CUSTOM_TOKEN", "bad name", strings.Repeat("A", 129)} {
		err := ValidateYAML(File{Harnesses: map[string]Harness{"omp": {EnvPassthrough: []string{name}}}})
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), name) {
			t.Errorf("invalid passthrough name accepted or echoed: %q", name)
		}
	}
	id := "x" + strings.Repeat("9-", 31) + "a"
	maxSpec := Harness{Path: path, Label: strings.Repeat("引", 128), LoginCommand: strings.Repeat("a", 256), AuthMethod: strings.Repeat("a", 256)}
	maxSpec.EnvPassthrough = []string{strings.Repeat("A", 128)}
	f := File{Harnesses: make(map[string]Harness, 64)}
	for i := 1; i < 64; i++ {
		f.Harnesses[fmt.Sprintf("agent-%d", i)] = Harness{Path: path}
		maxSpec.EnvPassthrough = append(maxSpec.EnvPassthrough, fmt.Sprintf("REGION_%d", i))
	}
	f.Harnesses[id] = maxSpec
	if err := ValidateYAML(f); err != nil || !ValidExternalHarnessID(id) {
		t.Fatalf("valid registry at bounds rejected: %v", err)
	}
	f.Harnesses["extra"] = Harness{Path: path}
	if !errors.Is(ValidateYAML(f), ErrInvalidConfig) {
		t.Fatal("accepted too many configured harnesses")
	}
	for _, h := range []Harness{
		{Label: maxSpec.Label + "!"}, {AuthMethod: maxSpec.AuthMethod + "a"}, {LoginCommand: maxSpec.LoginCommand + "a"},
		{EnvPassthrough: append(maxSpec.EnvPassthrough, "EXTRA")},
	} {
		if !errors.Is(ValidateYAML(File{Harnesses: map[string]Harness{"opencode": h}}), ErrInvalidConfig) {
			t.Error("accepted oversized harness settings")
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
