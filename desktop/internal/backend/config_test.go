package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	coredocs "github.com/edynasty/LumenCortex/docs"
	"github.com/edynasty/LumenCortex/hostapi"
)

func openRuntime(t *testing.T, workspace string) *Runtime {
	t.Helper()
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), workspace); err != nil {
		t.Fatal(err)
	}
	return r
}

func canonicalDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func waitStatus(t *testing.T, r *Runtime, sessionID, want string) Session {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		current, err := r.GetSession(context.Background(), sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status == want {
			return current
		}
		time.Sleep(15 * time.Millisecond)
	}
	current, _ := r.GetSession(context.Background(), sessionID)
	detail := ""
	if current.Cause != nil {
		detail = fmt.Sprintf(" cause=%s", current.Cause.Kind)
	}
	t.Fatalf("session %s status=%q%s, want %q", sessionID, current.Status, detail, want)
	return Session{}
}

func TestSchemaIdentityWithCore(t *testing.T) {
	desktop, err := os.ReadFile(filepath.Join("..", "..", "docs", "lumencortex.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(desktop, coredocs.ConfigSchema) {
		t.Fatal("docs/lumencortex.schema.json differs from Core's canonical schema (docs.ConfigSchema); copy Core's bytes")
	}
	if want := "https://raw.githubusercontent.com/edynasty/LumenCortex/main/docs/lumencortex.schema.json"; ProviderConfigSchema != want {
		t.Fatalf("ProviderConfigSchema=%q, want Core's $id %q", ProviderConfigSchema, want)
	}
}

func TestConfigStateReportsCoreCatalogWithoutCredentials(t *testing.T) {
	configPath := useConfigDir(t)
	t.Setenv("LCX_STATE_KEY", "SENTINEL_KEY_VALUE")
	writeFile(t, configPath, `{
  "model": "test/b",
  "failover": [],
  "providers": {
    "test": {
      "settings": {"baseURL": "http://127.0.0.1:1/v1", "apiKey": "{env:LCX_STATE_KEY}", "headers": {"X-Token": "SENTINEL_HEADER_VALUE"}},
      "models": {
        "a": {"modelID": "upstream-a", "limit": {"context": 1000, "output": 100}},
        "b": {"modelID": "upstream-b", "limit": {"context": 2000, "output": 200}, "reasoning": {"format": "reasoning-effort", "efforts": ["low", "high"]}},
        "plain": {"toolCalling": false, "limit": {"context": 1000, "output": 100}}
      }
    },
    "nokey": {"settings": {"baseURL": "http://127.0.0.1:2/v1", "apiKey": "{env:LCX_STATE_MISSING}"}, "models": {"m": {}}}
  }
}`)
	r := openRuntime(t, canonicalDir(t))
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Model != "test/b" || state.Trusted {
		t.Fatalf("model=%q trusted=%v", state.Model, state.Trusted)
	}
	if state.Failover == nil || state.Warnings == nil || state.Models == nil {
		t.Fatalf("collections must never be nil: %#v", state)
	}
	byRef := map[string]ModelInfo{}
	for _, m := range state.Models {
		byRef[string(m.Ref)] = m
	}
	if len(byRef) != 4 {
		t.Fatalf("catalog=%v", byRef)
	}
	if b := byRef["test/b"]; b.ModelID != "upstream-b" || b.Context != 2000 || b.Output != 200 || !b.ToolCalling ||
		b.APIKeyEnv != "LCX_STATE_KEY" || !b.APIKeySet || !reflect.DeepEqual(b.Efforts, []config.Effort{"low", "high"}) {
		t.Fatalf("test/b=%#v", b)
	}
	if byRef["test/plain"].ToolCalling {
		t.Fatal("toolCalling:false must be reported so the picker can exclude it")
	}
	if m := byRef["nokey/m"]; m.APIKeyEnv != "LCX_STATE_MISSING" || m.APIKeySet {
		t.Fatalf("nokey/m=%#v", m)
	}
	if state.GlobalPath != configPath || !strings.HasPrefix(state.GlobalDigest, "sha256:") {
		t.Fatalf("global path/digest=%q %q", state.GlobalPath, state.GlobalDigest)
	}
	raw, _ := json.Marshal(state)
	for _, secret := range []string{"SENTINEL_KEY_VALUE", "SENTINEL_HEADER_VALUE"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("ConfigState JSON contains %s: %s", secret, raw)
		}
	}
}

func TestConfigStateWithoutWorkspaceUsesGlobalConfigOnly(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	state, err := newTestRuntime(t).ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Workspace != "" || state.Trusted || state.Model != "test/a" || len(state.Models) != 2 {
		t.Fatalf("state=%#v", state)
	}
}

// The Settings sheet edits the global provider catalog before any project is open: the global
// scope needs no workspace, and the project scope is the only one that refuses without one.
func TestGlobalProviderCatalogNeedsNoWorkspace(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	r := newTestRuntime(t)

	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Scope != "global" || len(doc.Catalog.Providers) != 1 {
		t.Fatalf("doc=%#v", doc)
	}
	doc.Catalog.Providers["test"].Models["c"] = ProviderModel{Name: "Model C"}
	saved, err := r.SaveProviderCatalogScope("global", doc)
	if err != nil {
		t.Fatalf("saving the global catalog without a workspace: %v", err)
	}
	if _, ok := saved.Catalog.Providers["test"].Models["c"]; !ok || !strings.Contains(readFile(t, configPath), `"c"`) {
		t.Fatalf("saved=%#v\n%s", saved, readFile(t, configPath))
	}
	if _, err := r.ProviderCatalogScope("workspace"); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("reading the project scope without a workspace: err=%v, want ErrNoWorkspace", err)
	}
	if _, err := r.SaveProviderCatalogScope("workspace", doc); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("saving the project scope without a workspace: err=%v, want ErrNoWorkspace", err)
	}
	if _, err := r.SaveProviderCatalogScope("project", saved); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("project spelling redirected to global: %v", err)
	}
	if _, err := r.SaveProviderCatalogScope("unknown", saved); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("unknown scope redirected to global: %v", err)
	}
}

// Settings saves concurrency into the global file, keeping every other key, and the next state
// reports it. A stale digest and an out-of-bounds value write nothing.
func TestSaveConcurrencyWritesTheGlobalFileOnly(t *testing.T) {
	configPath := useConfigDir(t)
	writeFile(t, configPath, fmt.Sprintf(unmanagedFileFmt, `["test/b"]`, `{"X-Title": "keep"}`))
	r := newTestRuntime(t)
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Concurrency.Current != (AgentConcurrency{MaxAgents: 7, MaxChildrenPerParent: 5}) ||
		state.Concurrency.Default != (AgentConcurrency{MaxAgents: config.DefaultMaxAgents, MaxChildrenPerParent: config.DefaultMaxChildrenPerParent}) ||
		state.Concurrency.Max != (AgentConcurrency{MaxAgents: config.MaxMaxAgents, MaxChildrenPerParent: config.MaxMaxChildrenPerParent}) {
		t.Fatalf("concurrency=%+v", state.Concurrency)
	}
	before := readFile(t, configPath)

	if _, err := r.SaveConcurrency("sha256:stale", AgentConcurrency{MaxAgents: 2, MaxChildrenPerParent: 1}); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("stale digest err=%v, want PRECONDITION_FAILED", err)
	}
	if _, err := r.SaveConcurrency(state.GlobalDigest, AgentConcurrency{MaxAgents: config.MaxMaxAgents + 1, MaxChildrenPerParent: 1}); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("out of bounds err=%v, want INVALID_ARGUMENT", err)
	}
	if readFile(t, configPath) != before {
		t.Fatal("a refused save changed the file")
	}

	next, err := r.SaveConcurrency(state.GlobalDigest, AgentConcurrency{MaxAgents: 2, MaxChildrenPerParent: 1})
	if err != nil {
		t.Fatal(err)
	}
	if next.Concurrency.Current != (AgentConcurrency{MaxAgents: 2, MaxChildrenPerParent: 1}) || next.GlobalDigest == state.GlobalDigest {
		t.Fatalf("after save: %+v", next)
	}
	saved, err := config.ReadDocument(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if entry := saved.File.Agents["explore"]; len(entry.Models) != 1 || entry.Models[0].Model != "test/a" ||
		len(saved.File.Checks) != 1 || len(saved.File.TrustedWorkspaces) != 1 || saved.File.Effort == nil {
		t.Fatalf("save dropped unrelated keys: %+v", saved.File)
	}
}

// A global file with every field outside the editing DTO. A DTO save must change only the DTO's fields.
const unmanagedFileFmt = `{
  "$schema": "https://example.invalid/custom-schema.json",
  "model": "test/a",
  "failover": %s,
  "agents": {"explore": {"models": [{"model": "test/a"}]}},
  "effort": {"default": "medium"},
  "concurrency": {"maxAgents": 7, "maxChildrenPerParent": 5},
  "lsp": {"idleTimeoutSeconds": 120},
  "execution": {"shellTimeoutSeconds": 30},
  "checks": {"go-test": {"kind": "test", "command": "go test ./...", "timeoutSeconds": 60, "required": true}},
  "trustedWorkspaces": ["/trusted/one"],
  "providers": {
    "test": {
      "name": "Test",
      "package": "openai-compatible",
      "settings": {
        "baseURL": "http://127.0.0.1:1/v1",
        "apiKey": "{env:LCX_KEEP_KEY}",
        "promptCache": "24h",
        "headers": %s,
        "timeoutSeconds": 90,
        "idleTimeoutSeconds": 30
      },
      "models": {
        "a": {"name": "A", "modelID": "ua", "limit": {"context": 1000, "output": 100},
              "reasoning": {"format": "reasoning-effort", "efforts": ["low", "high"], "echo": "none"},
              "promptCache": "off", "toolCalling": true, "modalities": {"input": ["text", "image"]}},
        "b": {"modelID": "ub", "toolCalling": false}
      }
    }
  }
}`

func TestSaveProviderCatalogScopePreservesUnmanagedFields(t *testing.T) {
	cases := map[string]struct{ failover, headers string }{
		"populated":      {`["test/b"]`, `{"X-Title": "keep"}`},
		"explicit empty": {`[]`, `{}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := useConfigDir(t)
			writeFile(t, configPath, fmt.Sprintf(unmanagedFileFmt, tc.failover, tc.headers))
			var before map[string]any
			if err := json.Unmarshal([]byte(readFile(t, configPath)), &before); err != nil {
				t.Fatal(err)
			}
			r := newTestRuntime(t)
			doc, err := r.ProviderCatalogScope("global")
			if err != nil {
				t.Fatal(err)
			}
			if doc.Scope != "global" || doc.Catalog.Schema != "https://example.invalid/custom-schema.json" {
				t.Fatalf("doc=%#v", doc)
			}
			provider := doc.Catalog.Providers["test"]
			provider.Name = "Renamed"
			a := provider.Models["a"]
			a.Name = "A2"
			a.Limit = &ModelLimit{Context: 2000, Output: 100}
			provider.Models["a"] = a
			doc.Catalog.Providers["test"] = provider

			saved, err := r.SaveProviderCatalogScope("global", doc)
			if err != nil {
				t.Fatal(err)
			}
			if saved.Digest == doc.Digest || saved.Catalog.Providers["test"].Name != "Renamed" {
				t.Fatalf("saved=%#v", saved)
			}

			var after map[string]any
			if err := json.Unmarshal([]byte(readFile(t, configPath)), &after); err != nil {
				t.Fatal(err)
			}
			want := before
			test := want["providers"].(map[string]any)["test"].(map[string]any)
			test["name"] = "Renamed"
			modelA := test["models"].(map[string]any)["a"].(map[string]any)
			modelA["name"] = "A2"
			modelA["limit"].(map[string]any)["context"] = float64(2000)
			if !reflect.DeepEqual(after, want) {
				t.Fatalf("a DTO save changed fields outside the DTO\nwant %#v\n got %#v", want, after)
			}
		})
	}
}

func TestSaveProviderCatalogScopeDeletesOmittedProvidersAndModels(t *testing.T) {
	configPath := useConfigDir(t)
	writeFile(t, configPath, `{"model": "test/a", "providers": {
  "test": {"settings": {"baseURL": "http://127.0.0.1:1/v1"}, "models": {"a": {}, "b": {}}},
  "gone": {"settings": {"baseURL": "http://127.0.0.1:2/v1"}, "models": {"x": {}}}}}`)
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	delete(doc.Catalog.Providers, "gone")
	delete(doc.Catalog.Providers["test"].Models, "b")
	saved, err := r.SaveProviderCatalogScope("global", doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Catalog.Providers["gone"]; ok || len(saved.Catalog.Providers["test"].Models) != 1 {
		t.Fatalf("saved=%#v", saved.Catalog)
	}
}

// The provider panel saves a rename as "remove the old key, add the new one". Fields the DTO does
// not carry (headers, timeouts, toolCalling, reasoning) must move with the entry: dropping
// toolCalling:false would offer a model that cannot call tools to the agent loop.
func TestSaveProviderCatalogScopeRenameKeepsUnmanagedFields(t *testing.T) {
	// Use an {env:...} header so Core does not redact it to "[redacted]": Core's
	// restoreRedactedHeaders looks up "[redacted]" markers by provider ID in the pre-save revision,
	// so a literal header value cannot be preserved across a provider rename over Host API v1.7.
	const file = `{"model": "old/n", "providers": {"old": {"name": "Old",
  "settings": {"baseURL": "http://127.0.0.1:1/v1", "headers": {"X-Org": "{env:LCX_ORG}"}, "timeoutSeconds": 30, "promptCache": "off"},
  "models": {"m": {"toolCalling": false, "reasoning": {"format": "deepseek"}, "promptCache": "5m"}, "n": {}}}}}`
	move := func(m map[string]any, from, to string) {
		m[to] = m[from]
		delete(m, from)
	}
	cases := map[string]struct {
		edit func(*ProviderCatalog)
		want func(providers map[string]any, root map[string]any)
	}{
		"provider": {
			edit: func(c *ProviderCatalog) {
				p := c.Providers["old"]
				p.RenamedFrom = "old"
				delete(c.Providers, "old")
				c.Providers["new"] = p
				c.Model = "new/m"
			},
			want: func(providers, root map[string]any) {
				move(providers, "old", "new")
				root["model"] = "new/n"
			},
		},
		"model": {
			edit: func(c *ProviderCatalog) {
				models := c.Providers["old"].Models
				m := models["m"]
				m.RenamedFrom = "m"
				delete(models, "m")
				models["m2"] = m
				c.Model = "old/m2"
			},
			want: func(providers, root map[string]any) {
				move(providers["old"].(map[string]any)["models"].(map[string]any), "m", "m2")
				root["model"] = "old/n"
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := useConfigDir(t)
			writeFile(t, configPath, file)
			var want map[string]any
			if err := json.Unmarshal([]byte(file), &want); err != nil {
				t.Fatal(err)
			}
			r := newTestRuntime(t)
			doc, err := r.ProviderCatalogScope("global")
			if err != nil {
				t.Fatal(err)
			}
			tc.edit(&doc.Catalog)
			// A rename must move toolCalling:false, even while preflighting
			// the new primary. Refusal leaves the original revision usable.
			if _, err := r.SaveProviderCatalogScope("global", doc); !isHostCode(err, hostapi.CodeInvalidArgument) || readFile(t, configPath) != file {
				t.Fatalf("non-tool primary was not refused atomically: %v", err)
			}
			provider, _, _ := strings.Cut(doc.Catalog.Model, "/")
			doc.Catalog.Model = provider + "/n"
			if _, err := r.SaveProviderCatalogScope("global", doc); err != nil {
				t.Fatal(err)
			}
			var after map[string]any
			if err := json.Unmarshal([]byte(readFile(t, configPath)), &after); err != nil {
				t.Fatal(err)
			}
			tc.want(want["providers"].(map[string]any), want)
			want["$schema"] = after["$schema"]
			if !reflect.DeepEqual(after, want) {
				t.Fatalf("rename lost or changed fields\nwant %#v\n got %#v", want, after)
			}
		})
	}
}

// Without renamedFrom a new key is a new entry: nothing is inherited from a removed one.
func TestSaveProviderCatalogScopeNewProviderInheritsNothing(t *testing.T) {
	configPath := useConfigDir(t)
	writeFile(t, configPath, `{"model": "old/m", "providers": {"old": {
  "settings": {"baseURL": "http://127.0.0.1:1/v1", "headers": {"X-Org": "org"}}, "models": {"m": {"toolCalling": false}}}}}`)
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	p := doc.Catalog.Providers["old"]
	delete(doc.Catalog.Providers, "old")
	doc.Catalog.Providers["new"] = p
	doc.Catalog.Model = "new/m"
	if _, err := r.SaveProviderCatalogScope("global", doc); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, configPath)
	if strings.Contains(got, "X-Org") || strings.Contains(got, "toolCalling") {
		t.Fatalf("a new provider inherited a removed provider's fields: %s", got)
	}
}

func TestSaveProviderCatalogScopeConflictLeavesFileUnchanged(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	// Another writer (the CLI, an editor) changes the file after the UI read it.
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/b")
	before := readFile(t, configPath)

	doc.Catalog.Model = "test/a"
	_, err = r.SaveProviderCatalogScope("global", doc)
	if !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("err=%v, want PRECONDITION_FAILED", err)
	}
	if readFile(t, configPath) != before {
		t.Fatal("a conflicting save modified the file")
	}
}

func TestProviderCatalogSelectedYAMLAndRoleCAS(t *testing.T) {
	legacy := useConfigDir(t)
	global := filepath.Join(filepath.Dir(legacy), "lumencortex.yml")
	workspace := canonicalDir(t)
	project := filepath.Join(workspace, "lumencortex.yaml")
	writeFile(t, global, `# routing
roles:
  default: [p/a:low, p/b:high]
  audit: p/b
providers:
  p:
    settings: {baseURL: 'http://127.0.0.1:1/v1', serviceTier: priority, promptCache: 24h}
    models:
      a: {serviceTier: none, promptCache: off, reasoning: {efforts: []}}
      b: {}
`)
	writeFile(t, project, "# local\nroles:\n  smol: p/a:low\n")
	r := openRuntime(t, workspace)
	state, err := r.ConfigState()
	if err != nil || state.GlobalPath != global || state.WorkspacePath != project || state.Model != "p/a" || !reflect.DeepEqual(state.Failover, []string{"p/b"}) {
		t.Fatalf("selected files or effective default: %+v, %v", state, err)
	}
	doc, err := r.ProviderCatalogScope("global")
	if err != nil || doc.Path != global || doc.Catalog.Model != "" || doc.Catalog.Providers["p"].Settings.ServiceTier != "priority" || doc.Catalog.Providers["p"].Models["a"].ServiceTier != "none" {
		t.Fatalf("read global: %+v, %v", doc, err)
	}
	provider := doc.Catalog.Providers["p"]
	model := provider.Models["a"]
	if provider.Settings.PromptCache != "24h" || model.PromptCache != "off" {
		t.Fatalf("missing cache policies: provider=%q model=%q", provider.Settings.PromptCache, model.PromptCache)
	}
	provider.Settings.ServiceTier = "flex"
	provider.Settings.PromptCache = "5m"
	model.ServiceTier = "priority"
	model.PromptCache = ""
	provider.Models["a"] = model
	doc.Catalog.Providers["p"] = provider
	doc.Catalog.Roles["default"] = config.RoleChain{"p/b:high", "p/a:low"}
	saved, err := r.SaveProviderCatalogScope("global", doc)
	if err != nil || saved.Digest == doc.Digest || saved.Path != global || !reflect.DeepEqual(saved.Catalog.Roles, doc.Catalog.Roles) {
		t.Fatalf("save global: %+v, %v", saved, err)
	}
	raw := readFile(t, global)
	if !strings.Contains(raw, "# routing") || !strings.Contains(raw, "serviceTier: flex") || !strings.Contains(raw, "serviceTier: priority") || !strings.Contains(raw, "efforts: []") {
		t.Fatalf("missing YAML metadata or explicit overrides:\n%s", raw)
	}
	if strings.Count(raw, "promptCache:") != 1 || !strings.Contains(raw, "promptCache: 5m") || saved.Catalog.Providers["p"].Models["a"].PromptCache != "" {
		t.Fatalf("expected a provider cache policy and no override:\n%s", raw)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("unexpected JSON sibling: %v", err)
	}
	if _, err := r.SaveProviderCatalogScope("global", doc); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("stale global edit: %v", err)
	}
	delete(saved.Catalog.Providers["p"].Models, "a")
	if _, err := r.SaveProviderCatalogScope("global", saved); !errors.Is(err, config.ErrInvalidConfig) || readFile(t, global) != raw {
		t.Fatalf("orphaned role candidate: %v", err)
	}
	ws, err := r.ProviderCatalogScope("workspace")
	if err != nil || ws.Path != project {
		t.Fatalf("read project: %+v, %v", ws, err)
	}
	ws.Catalog.Roles["smol"] = config.RoleChain{"p/b:medium"}
	if _, err := r.SaveProviderCatalogScope("workspace", ws); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, project); !strings.Contains(got, "# local") || !strings.Contains(got, "p/b:medium") || readFile(t, global) != raw {
		t.Fatalf("wrong project edit:\n%s", got)
	}
}

func TestGlobalSavesRespectWorkspaceRoleTrust(t *testing.T) {
	global := filepath.Join(filepath.Dir(useConfigDir(t)), "lumencortex.yaml")
	workspace := canonicalDir(t)
	project := filepath.Join(workspace, "lumencortex.yaml")
	writeFile(t, global, `providers:
  p:
    settings: {baseURL: 'http://127.0.0.1:1/v1'}
    models: {a: {}, b: {}, c: {}}
roles:
  default: p/a
  smol: p/c
`)
	const local = `roles:
  smol: missing/model
  audit: p/b:low
providers:
  local:
    models: {only: {}}
`
	writeFile(t, project, local)
	r := openRuntime(t, workspace)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	p := doc.Catalog.Providers["p"]
	p.Name = "Edited"
	doc.Catalog.Providers["p"] = p
	saved, err := r.SaveProviderCatalogScope("global", doc)
	if err != nil || saved.Catalog.Providers["p"].Name != "Edited" {
		t.Fatalf("global provider edit with ignored workspace role: %+v, %v", saved, err)
	}
	catalog, err := r.SaveAgent(saved.Digest, AgentEntry{ID: "ask", Effort: "medium"})
	if err != nil {
		t.Fatal(err)
	}
	if findAgent(t, catalog, "ask").Effort != "medium" || findAgent(t, catalog, "explore").FirstModel != "p/c" {
		t.Fatal("agent edit or global smol fallback did not survive reload")
	}
	before := readFile(t, global)
	for _, key := range []string{"b", "c"} {
		// b is selected by the accepted workspace role; c by the global fallback of the rejected one.
		doc, err := r.ProviderCatalogScope("global")
		if err != nil {
			t.Fatal(err)
		}
		delete(doc.Catalog.Providers["p"].Models, key)
		if _, err := r.SaveProviderCatalogScope("global", doc); !errors.Is(err, config.ErrInvalidConfig) || !strings.Contains(err.Error(), "p/"+key) {
			t.Fatalf("removed an effective role candidate p/%s: %v", key, err)
		}
	}
	doc, err = r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	doc.Catalog.Roles["smol"] = config.RoleChain{"local/only"}
	if _, err := r.SaveProviderCatalogScope("global", doc); !errors.Is(err, config.ErrInvalidConfig) || !strings.Contains(err.Error(), "local/only") {
		t.Fatalf("untrusted workspace provider satisfied a global role: %v", err)
	}
	if readFile(t, global) != before || readFile(t, project) != local {
		t.Fatal("refused edits changed configuration or a global save touched the project")
	}
}

func TestSaveProviderCatalogScopeCreatesMissingFile(t *testing.T) {
	configPath := useConfigDir(t)
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Digest != "" || len(doc.Catalog.Providers) != 0 {
		t.Fatalf("missing file must read as an empty document with an empty digest: %#v", doc)
	}
	// The panel indexes catalog.providers directly; an omitted field broke adding a first provider.
	if raw, _ := json.Marshal(doc); !strings.Contains(string(raw), `"providers":{}`) {
		t.Fatalf("an empty catalog must send providers as {}: %s", raw)
	}
	doc.Catalog.Providers = map[string]ProviderDefinition{"p": {Settings: ProviderSettings{BaseURL: "http://127.0.0.1:1/v1"}, Models: map[string]ProviderModel{"m": {}}}}
	doc.Catalog.Model = "p/m"
	saved, err := r.SaveProviderCatalogScope("global", doc)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Digest == "" || !strings.Contains(readFile(t, configPath), `"$schema": "`+ProviderConfigSchema+`"`) {
		t.Fatalf("saved=%#v\n%s", saved, readFile(t, configPath))
	}
	// A second creation from the same stale empty digest is a conflict.
	if _, err := r.SaveProviderCatalogScope("global", doc); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("err=%v, want PRECONDITION_FAILED", err)
	}
}

func TestSaveRejectsLiteralKeyWithoutEchoingIt(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	before := readFile(t, configPath)
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	provider := doc.Catalog.Providers["test"]
	provider.Settings.APIKey = "sk-SENTINEL_LITERAL_KEY"
	doc.Catalog.Providers["test"] = provider
	_, err = r.SaveProviderCatalogScope("global", doc)
	if !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("err=%v, want INVALID_ARGUMENT", err)
	}
	if strings.Contains(err.Error(), "SENTINEL_LITERAL_KEY") {
		t.Fatalf("the error echoes the literal key: %v", err)
	}
	if readFile(t, configPath) != before {
		t.Fatal("a rejected save modified the file")
	}
}

func TestSaveRefusesToOrphanModelReferences(t *testing.T) {
	configPath := useConfigDir(t)
	writeFile(t, configPath, `{"model": "test/a", "failover": ["test/b"], "providers": {
  "test": {"settings": {"baseURL": "http://127.0.0.1:1/v1"}, "models": {"a": {}, "b": {}}}}}`)
	before := readFile(t, configPath)
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	delete(doc.Catalog.Providers["test"].Models, "b")
	// Desktop refuses before config.patch: the daemon checks only the schema on a patch.
	if _, err := r.SaveProviderCatalogScope("global", doc); !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("err=%v, want ErrInvalidConfig for the orphaned failover model", err)
	}
	if after := readFile(t, configPath); after != before {
		t.Fatalf("a refused save modified the file:\nbefore: %s\nafter:  %s", before, after)
	}
	// The saved file would otherwise make every later Load fail.
	if _, err := config.Load(""); err != nil {
		t.Fatal(err)
	}
}

func TestSaveProviderCatalogScopeInheritedResponsesProtocol(t *testing.T) {
	global := useConfigDir(t)
	workspace := canonicalDir(t)
	project := filepath.Join(workspace, ProviderConfigFilename)
	writeFile(t, global, fmt.Sprintf(`{"trustedWorkspaces":[%q],"providers":{"p":{
		"package":"openai-responses","settings":{"baseURL":"http://127.0.0.1:1/v1","promptCache":"24h"}
	}}}`, workspace))
	writeFile(t, project, `{"providers":{"p":{"models":{"m":{"promptCache":"off"}}}}}`)
	r := openRuntime(t, workspace)
	doc, err := r.ProviderCatalogScope("workspace")
	if err != nil {
		t.Fatal(err)
	}
	before := readFile(t, project)
	models := doc.Catalog.Providers["p"].Models
	m := models["m"]
	m.Reasoning = &ModelReasoning{Format: "deepseek"}
	models["m"] = m
	if _, err := r.SaveProviderCatalogScope("workspace", doc); !errors.Is(err, config.ErrInvalidConfig) || !strings.Contains(err.Error(), "providers.p.models.m.reasoning.format") {
		t.Fatalf("inherited Responses accepted a chat-only format: %v", err)
	}
	if readFile(t, project) != before {
		t.Fatal("a refused save changed the workspace file")
	}
	m.Reasoning = &ModelReasoning{Efforts: []string{"minimal", "max"}}
	models["m"] = m
	saved, err := r.SaveProviderCatalogScope("workspace", doc)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Catalog.Providers["p"].Package != "" {
		t.Fatal("editing a model pinned the inherited protocol")
	}
	cfg, err := config.Load(workspace)
	if err != nil {
		t.Fatal(err)
	}
	model, err := cfg.Resolve("p/m")
	if err != nil {
		t.Fatal(err)
	}
	if model.Package != "openai-responses" || model.PromptCache != "off" || model.ReasoningFormat != "reasoning-object" || !reflect.DeepEqual(model.Efforts, []config.Effort{"minimal", "max"}) {
		t.Fatalf("protocol=%q cache=%q format=%q efforts=%v", model.Package, model.PromptCache, model.ReasoningFormat, model.Efforts)
	}
}

func TestSaveProviderCatalogScopeValidatesCachePolicies(t *testing.T) {
	path := useConfigDir(t)
	const original = `{"providers":{"p":{"package":"anthropic-messages","settings":{"baseURL":"http://127.0.0.1:1/v1"},"models":{"m":{}}}}}`
	writeFile(t, path, original)
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []struct{ provider, model string }{{"24h", "off"}, {"1h", "24h"}, {"5m", "invalid"}} {
		p := doc.Catalog.Providers["p"]
		p.Settings.PromptCache = invalid.provider
		p.Models["m"] = ProviderModel{PromptCache: invalid.model}
		doc.Catalog.Providers["p"] = p
		if _, err := r.SaveProviderCatalogScope("global", doc); !isHostCode(err, hostapi.CodeInvalidArgument) || readFile(t, path) != original {
			t.Fatalf("invalid policies %+v were accepted or changed the file: %v", invalid, err)
		}
	}
	p := doc.Catalog.Providers["p"]
	p.Settings.PromptCache = "1h"
	p.Models["m"] = ProviderModel{PromptCache: "off"}
	doc.Catalog.Providers["p"] = p
	saved, err := r.SaveProviderCatalogScope("global", doc)
	if err != nil || saved.Catalog.Providers["p"].Settings.PromptCache != "1h" || saved.Catalog.Providers["p"].Models["m"].PromptCache != "off" {
		t.Fatalf("cache policies did not round-trip: %+v, %v", saved.Catalog, err)
	}
}

func TestWorkspaceScopeIsSeparateFromGlobal(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	workspace := canonicalDir(t)
	r := openRuntime(t, workspace)

	doc, err := r.ProviderCatalogScope("workspace")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Scope != "workspace" || doc.Digest != "" {
		t.Fatalf("doc=%#v", doc)
	}
	doc.Catalog.Model = "test/b"
	if _, err := r.SaveProviderCatalogScope("workspace", doc); err != nil {
		t.Fatal(err)
	}
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Model != "test/b" {
		t.Fatalf("an untrusted workspace may still choose among global models: model=%q warnings=%v", state.Model, state.Warnings)
	}
	if got := readFile(t, configPath); !strings.Contains(got, `"model": "test/a"`) {
		t.Fatalf("workspace save touched the global file: %s", got)
	}
	if _, err := newTestRuntime(t).ProviderCatalogScope("workspace"); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("err=%v, want ErrNoWorkspace", err)
	}
}

func TestConfigPatchRejectsWorkspaceSwitchBeforePublish(t *testing.T) {
	global := useConfigDir(t)
	writeTestCatalog(t, global, "http://127.0.0.1:1/v1", "test/a")
	first, second := canonicalDir(t), canonicalDir(t)
	r := openRuntime(t, first)
	doc, err := r.ProviderCatalogScope("workspace")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.OpenWorkspace(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if _, err := r.daemonPatchDocument(t.Context(), first, "workspace", doc.Digest, []byte(`{"model":"test/b"}`)); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("configuration write followed the new attachment: %v", err)
	}
	if _, err := os.Stat(filepath.Join(second, ProviderConfigFilename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected configuration created in the new workspace: %v", err)
	}
}

func TestTrustWorkspaceWritesCanonicalEntryAndEnablesWorkspaceProvider(t *testing.T) {
	configPath := useConfigDir(t)
	t.Setenv("LCX_WS_KEY", "ws-secret")
	global := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { replyText(w, "global") }))
	defer global.Close()
	var wsRequests atomic.Int32
	var wsAuth, wsModel atomic.Value
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		wsRequests.Add(1)
		wsAuth.Store(req.Header.Get("Authorization"))
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		wsModel.Store(body.Model)
		replyText(w, "workspace")
	}))
	defer ws.Close()
	writeFile(t, configPath, fmt.Sprintf(`{
  "model": "test/a",
  "failover": [],
  "providers": {"test": {"settings": {"baseURL": %q}, "models": {"a": {"modelID": "upstream-a"}}}}
}`, global.URL+"/v1"))

	workspace := canonicalDir(t)
	writeFile(t, filepath.Join(workspace, "lumencortex.json"), fmt.Sprintf(`{
  "model": "ws/m",
  "providers": {"ws": {"settings": {"baseURL": %q, "apiKey": "{env:LCX_WS_KEY}"}, "models": {"m": {"modelID": "ws-upstream"}}}}
}`, ws.URL+"/v1"))
	r := openRuntime(t, workspace)

	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Trusted || state.Model != "test/a" {
		t.Fatalf("trusted=%v model=%q", state.Trusted, state.Model)
	}
	for _, m := range state.Models {
		if m.Ref == "ws/m" {
			t.Fatal("an untrusted workspace provider is in the catalog")
		}
	}
	var dropped []string
	for _, w := range state.Warnings {
		if w.Code == config.WarnUntrustedOverride {
			dropped = append(dropped, w.Key)
			if w.TrustEntry != workspace || w.TrustFile != configPath {
				t.Fatalf("trust target=%q file=%q, want %q %q", w.TrustEntry, w.TrustFile, workspace, configPath)
			}
		}
	}
	if !reflect.DeepEqual(dropped, []string{"providers.ws", "model"}) {
		t.Fatalf("dropped=%v", dropped)
	}

	var refusal *StartRefusal
	session, err := r.CreateSession(context.Background(), "untrusted provider")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(context.Background(), session.ID, AgentConfig{ModelRef: "ws/m", MaxSteps: 2}); !errors.As(err, &refusal) || refusal.Reason != hostapi.StartUnknownModel {
		t.Fatalf("Start of an untrusted workspace model: %v, want the unknown_model refusal", err)
	}
	if wsRequests.Load() != 0 {
		t.Fatal("an untrusted workspace provider received a request")
	}
	if current, _ := r.GetSession(context.Background(), session.ID); current.Status == "running" || current.ModelRef != "" {
		t.Fatalf("a refused Start changed the session: %#v", current)
	}

	globalBefore := readFile(t, configPath)
	if _, err := r.TrustWorkspace("sha256:stale", r.Generation()); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("stale digest: %v, want PRECONDITION_FAILED", err)
	}
	if readFile(t, configPath) != globalBefore {
		t.Fatal("a conflicting trust changed the global file")
	}

	trusted, err := r.TrustWorkspace(state.GlobalDigest, r.Generation())
	if err != nil {
		t.Fatal(err)
	}
	if !trusted.Trusted || trusted.Model != "ws/m" || trusted.GlobalDigest == state.GlobalDigest {
		t.Fatalf("trusted=%v model=%q digest=%q", trusted.Trusted, trusted.Model, trusted.GlobalDigest)
	}
	var file map[string]any
	if err := json.Unmarshal([]byte(readFile(t, configPath)), &file); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(file["trustedWorkspaces"], []any{workspace}) {
		t.Fatalf("trustedWorkspaces=%v, want [%s]", file["trustedWorkspaces"], workspace)
	}
	if _, ok := file["failover"]; !ok || file["providers"] == nil {
		t.Fatalf("trust dropped unrelated fields: %v", file)
	}

	if _, err := r.StartAgent(context.Background(), session.ID, AgentConfig{ModelRef: "ws/m", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, r, session.ID, "completed")
	if done.ModelRef != "ws/m" || wsAuth.Load() != "Bearer ws-secret" || wsModel.Load() != "ws-upstream" || wsRequests.Load() == 0 {
		t.Fatalf("modelRef=%q auth=%v model=%v requests=%d", done.ModelRef, wsAuth.Load(), wsModel.Load(), wsRequests.Load())
	}

	again, err := r.TrustWorkspace(trusted.GlobalDigest, r.Generation())
	if err != nil {
		t.Fatal(err)
	}
	if !again.Trusted || again.GlobalDigest != trusted.GlobalDigest {
		t.Fatalf("trusting a trusted workspace rewrote the file: %q vs %q", again.GlobalDigest, trusted.GlobalDigest)
	}
	if _, err := newTestRuntime(t).TrustWorkspace("", 0); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("err=%v, want ErrNoWorkspace", err)
	}
}

func TestTrustWorkspaceCreatesGlobalFileWhenMissing(t *testing.T) {
	configPath := useConfigDir(t)
	workspace := canonicalDir(t)
	r := openRuntime(t, workspace)
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.GlobalDigest != "" {
		t.Fatalf("digest=%q, a missing file has an empty digest", state.GlobalDigest)
	}
	trusted, err := r.TrustWorkspace(state.GlobalDigest, r.Generation())
	if err != nil {
		t.Fatal(err)
	}
	if !trusted.Trusted || !strings.Contains(readFile(t, configPath), workspace) {
		t.Fatalf("trusted=%v file=%s", trusted.Trusted, readFile(t, configPath))
	}
}

func TestBridgeResultsCarryNoCredentialsAcrossARun(t *testing.T) {
	configPath := useConfigDir(t)
	t.Setenv("LCX_RUN_KEY", "SENTINEL_KEY_VALUE")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer SENTINEL_KEY_VALUE" || req.Header.Get("X-Title") != "SENTINEL_HEADER_VALUE" {
			t.Errorf("the run request lacks the provider's key or header")
		}
		replyText(w, "done")
	}))
	defer server.Close()
	writeFile(t, configPath, fmt.Sprintf(`{"model": "test/a", "providers": {"test": {
  "settings": {"baseURL": %q, "apiKey": "{env:LCX_RUN_KEY}", "headers": {"X-Title": "SENTINEL_HEADER_VALUE"}},
  "models": {"a": {"limit": {"context": 32768, "output": 4096}}}}}}`, server.URL+"/v1"))
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "credential isolation")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, r, session.ID, "completed")

	state, _ := r.ConfigState()
	doc, _ := r.ProviderCatalogScope("global")
	saved, _ := r.SaveProviderCatalogScope("global", doc)
	models, _ := r.DiscoverProviderModels(ctx, "global", "test")
	connection, _ := r.TestProviderConnection(ctx, "global", "test", "SENTINEL_KEY_VALUE")
	current, _ := r.GetSession(ctx, session.ID)
	messages, _ := recentRows(ctx, r, session.ID, 50)
	workspaceState, _ := r.State(ctx)
	for name, value := range map[string]any{
		"ConfigState": state, "ProviderCatalogDocument": doc, "saved": saved,
		"discovery": models, "connection": connection, "Session": current, "Messages": messages, "WorkspaceState": workspaceState,
	} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"SENTINEL_KEY_VALUE", "SENTINEL_HEADER_VALUE"} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("%s JSON contains %s", name, secret)
			}
		}
	}
}

// A file Core refuses must not have its secret material echoed back into the bridge error that
// the UI displays: a literal key, and header values in a schema-invalid or truncated file.
func TestConfigErrorsDoNotEchoSecrets(t *testing.T) {
	for name, content := range map[string]string{
		"literal key":    `{"model":"p/m","providers":{"p":{"settings":{"baseURL":"http://127.0.0.1:1/v1","apiKey":"sk-SECRETSENTINEL123"},"models":{"m":{}}}}}`,
		"invalid header": `{"providers":{"p":{"settings":{"baseURL":"http://x/v1","headers":{"Authorization":"Bearer SECRETSENTINEL"}},"models":{"m":{"bogus":1}}}}}`,
		"truncated":      `{"providers":{"p":{"settings":{"headers":{"X":"SECRETSENTINEL"`,
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, useConfigDir(t), content)
			r := newTestRuntime(t)
			_, stateErr := r.ConfigState()
			_, docErr := r.ProviderCatalogScope("global")
			for _, err := range []error{stateErr, docErr} {
				if err == nil {
					t.Fatal("Core accepted a file it must refuse")
				}
				if strings.Contains(err.Error(), "SECRETSENTINEL") {
					t.Fatalf("error echoes secret material: %v", err)
				}
			}
		})
	}
}

// Concurrent saves from the same read race on the digest: exactly one writes, every other one is a
// conflict, and the file holds the winner's change only.
func TestConcurrentSavesFromOneReadHaveExactlyOneWinner(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	r := newTestRuntime(t)
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := doc
			d.Catalog.Providers = map[string]ProviderDefinition{}
			for id, p := range doc.Catalog.Providers {
				d.Catalog.Providers[id] = p
			}
			p := d.Catalog.Providers["test"]
			p.Name = fmt.Sprintf("writer-%d", i)
			d.Catalog.Providers["test"] = p
			_, errs[i] = r.SaveProviderCatalogScope("global", d)
		}()
	}
	wg.Wait()
	winner := -1
	for i, err := range errs {
		switch {
		case err == nil && winner < 0:
			winner = i
		case err == nil:
			t.Fatalf("writers %d and %d both saved", winner, i)
		case !isHostCode(err, hostapi.CodePreconditionFailed):
			t.Fatalf("writer %d: %v, want PRECONDITION_FAILED", i, err)
		}
	}
	if winner < 0 {
		t.Fatal("no writer saved")
	}
	if got := readFile(t, configPath); !strings.Contains(got, fmt.Sprintf(`"writer-%d"`, winner)) || strings.Count(got, "writer-") != 1 {
		t.Fatalf("file does not hold exactly the winner's change (writer-%d):\n%s", winner, got)
	}
}

// A workspace opened through a symlink is trusted under its canonical path only.
func TestTrustThroughSymlinkStoresCanonicalPath(t *testing.T) {
	configPath := useConfigDir(t)
	writeTestCatalog(t, configPath, "http://127.0.0.1:1/v1", "test/a")
	real := canonicalDir(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(real, config.FileName), `{"providers":{"ws":{"settings":{"baseURL":"http://127.0.0.1:1/v1"},"models":{"x":{}}}}}`)
	r := openRuntime(t, link)
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Trusted {
		t.Fatal("trusted before trust")
	}
	if state, err = r.TrustWorkspace(state.GlobalDigest, r.Generation()); err != nil {
		t.Fatal(err)
	}
	global := readFile(t, configPath)
	if !state.Trusted || !strings.Contains(global, strconv.Quote(real)) || strings.Contains(global, link) {
		t.Fatalf("trusted=%v; want only the canonical entry %q:\n%s", state.Trusted, real, global)
	}
}
