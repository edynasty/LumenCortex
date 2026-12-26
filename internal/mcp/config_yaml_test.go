package mcp

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

func writeMCPFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestYAMLLayersTrustAndAtomicEdits(t *testing.T) {
	store := isolatedMCPStore(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ws := t.TempDir()
	global := filepath.Join(filepath.Dir(store.Path()), "mcp.yaml")
	project := filepath.Join(ws, "mcp.yml")
	writeMCPFixture(t, global, `# global settings
servers:
  shared:
    type: http # remote transport
    url: https://example.test/mcp
    headers:
      Authorization: 'Bearer {secret:svc.key}' # rotated outside the file
`)
	const local = `# project settings
servers:
  shared:
    command: local # keep inline
    args:
      - |
        first
        second
    env:
      API_KEY: '{env:MCP_TEST_API_KEY}'
`
	writeMCPFixture(t, project, local)
	t.Setenv("MCP_TEST_API_KEY", "never-persist-this-value")
	globalJSON := filepath.Join(filepath.Dir(global), config.MCPFileName)
	legacyJSON := filepath.Join(ws, ".lumencortex", config.MCPFileName)
	r, err := NewLayeredRegistry(ws, globalJSON, legacyJSON)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	trust := trustedProject(r, false)
	if got := r.Configs(); len(got) != 1 || got[0].Scope != ScopeGlobal || got[0].Transport != TransportHTTP {
		t.Fatal("an untrusted project shadowed the global server")
	}
	if got, err := r.ConfigsScope(ScopeProject); err != nil || len(got) != 1 || !got[0].BlockedByTrust {
		t.Fatalf("expected a blocked project entry: %v", err)
	}
	trust.Store(true)
	if got := r.Configs(); len(got) != 1 || got[0].Scope != ScopeProject || got[0].Command != "local" {
		t.Fatal("trusted workspace did not select its own server")
	}
	servers, digest, err := ReadConfigDocument(project)
	if err != nil || digest != configDigest([]byte(local)) {
		t.Fatalf("CAS must cover comments and original bytes: %v", err)
	}
	server := servers["shared"]
	server.Name = "edited"
	servers["shared"] = server
	updated, err := SaveProjectConfigCAS(project, servers, digest)
	if err != nil || updated == digest {
		t.Fatalf("project CAS: %v", err)
	}
	if _, err := SaveProjectConfigCAS(project, servers, digest); !errors.Is(err, ErrConfigConflict) || !errors.Is(err, ErrSaveUnpublished) {
		t.Fatalf("stale project CAS: %v", err)
	}
	if err := r.Upsert(Config{ID: "other", Command: "helper"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Delete("other"); err != nil {
		t.Fatal(err)
	}
	if err := r.UpsertScope(ScopeGlobal, Config{ID: "global-only", Command: "helper"}); err != nil {
		t.Fatal(err)
	}
	for path, markers := range map[string][]string{
		project: {"# project settings", "# keep inline", "- |", "{env:MCP_TEST_API_KEY}"},
		global:  {"# global settings", "# remote transport", "# rotated outside the file", "{secret:svc.key}"},
	} {
		raw, err := os.ReadFile(path)
		if err != nil || bytes.Contains(raw, []byte("never-persist-this-value")) {
			t.Fatalf("unsafe output for %s: %v", path, err)
		}
		for _, m := range markers {
			if !bytes.Contains(raw, []byte(m)) {
				t.Errorf("%s lost marker %q", path, m)
			}
		}
		if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
			t.Errorf("unexpected file permissions: %v", err)
		}
		m, d, err := ReadConfigDocument(path)
		if err != nil || d != configDigest(raw) {
			t.Fatalf("saved digest for %s: %v", path, err)
		}
		if path == project && (len(m) != 1 || m["shared"].Name != "edited" || len(m["shared"].Args) != 1 || m["shared"].Args[0] != "first\nsecond\n") {
			t.Fatal("delta did not preserve CAS edit or literal block")
		}
		if path == global && (len(m) != 2 || m["global-only"].Command != "helper") {
			t.Fatal("global edit applied to wrong scope")
		}
	}
	for _, path := range []string{globalJSON, legacyJSON} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected JSON sibling: %s", path)
		}
	}
}

func TestMCPNewYAMLAndCommentOnlyConflict(t *testing.T) {
	isolatedMCPStore(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "mcp.yml")
	servers := map[string]Config{"local": {Command: "helper"}}
	digest, err := SaveProjectConfigCAS(path, servers, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte("servers:\n  local:")) || configDigest(raw) != digest {
		t.Fatalf("new document should be two-space YAML: %v", err)
	}
	updated := "# external edit\n" + string(raw)
	writeMCPFixture(t, path, updated)
	if _, err := SaveProjectConfigCAS(path, nil, digest); !errors.Is(err, ErrConfigConflict) {
		t.Fatalf("comment-only change did not cause CAS conflict: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != updated {
		t.Fatal("stale writer lost the user's comment")
	}
}

func TestMCPProjectSelectionAndAmbiguity(t *testing.T) {
	isolatedMCPStore(t)
	for _, rel := range []string{"mcp.yaml", "mcp.yml", "mcp.json", ".lumencortex/mcp.yaml", ".lumencortex/mcp.yml", ".lumencortex/mcp.json"} {
		ws := t.TempDir()
		want := filepath.Join(ws, rel)
		writeMCPFixture(t, want, "{}\n")
		if path, err := ProjectConfigPath(ws); err != nil || path != want {
			t.Errorf("selected %s, want %s: %v", path, want, err)
		}
	}
	ws := t.TempDir()
	writeMCPFixture(t, filepath.Join(ws, "mcp.yml"), "{}\n")
	path := filepath.Join(ws, "mcp.yaml")
	writeMCPFixture(t, path, "servers: {}\n")
	if got, err := ProjectConfigPath(ws); err != nil || got != path {
		t.Fatalf(".yaml precedence: %s %v", got, err)
	}
	r, err := NewRegistry(ws, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	writeMCPFixture(t, filepath.Join(ws, ".lumencortex", "mcp.json"), "{}\n")
	if _, err := ProjectConfigPath(ws); err == nil || !strings.Contains(err.Error(), "keep only one") {
		t.Fatalf("root and hidden layer are ambiguous: %v", err)
	}
	if err := r.Upsert(Config{ID: "unsafe", Command: "helper"}); err == nil {
		t.Fatal("registry wrote through a newly ambiguous project layer")
	}
	if _, err := SaveProjectConfigCAS(path, nil, configDigest([]byte("servers: {}\n"))); err == nil {
		t.Fatal("project CAS ignored conflicting hidden layer")
	}
	writeMCPFixture(t, filepath.Join(ws, config.MCPFileName), "{}\n")
	if _, _, err := ReadConfigDocument(path); err == nil || !strings.Contains(err.Error(), "keep only one") {
		t.Fatalf("JSON/YAML pair was not rejected: %v", err)
	}
	if _, err := SaveConfigCAS(path, nil, configDigest([]byte("servers: {}\n"))); err == nil {
		t.Fatal("CAS accepted a JSON/YAML pair")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "servers: {}\n" {
		t.Fatal("ambiguous edit changed the file")
	}
}

func TestStdioStoredSecretRoundTrip(t *testing.T) {
	store := isolatedMCPStore(t)
	const name, ref, key = "fixture.private", "{secret:fixture.private}", "LCX_MCP_FIXTURE"
	for _, suffix := range []string{".json", ".yaml"} {
		path := filepath.Join(t.TempDir(), "mcp"+suffix)
		cfg := Config{Command: "helper", Env: map[string]string{key: ref, "MCP_SECRET": ref}}
		if _, err := SaveConfigCAS(path, map[string]Config{"local": cfg}, ""); err != nil {
			t.Fatal(err)
		}
		servers, _, err := ReadConfigDocument(path)
		if err != nil || servers["local"].Env[key] != ref {
			t.Fatalf("reference did not round-trip: %v", err)
		}
		for _, marker := range []string{"fixture-first-{env:UNSET}", "fixture-rotated"} {
			if err := store.Set(name, marker); err != nil {
				t.Fatal(err)
			}
			var sensitive credentials
			env, err := resolvedEnv(servers["local"], &sensitive, config.Execution{})
			if err != nil || !slices.Contains(env, key+"="+marker) || !sensitive.contains("echo="+marker) {
				t.Fatal("launch did not resolve and protect the current opaque value")
			}
			raw, err := os.ReadFile(path)
			if err != nil || bytes.Contains(raw, []byte(marker)) || !bytes.Contains(raw, []byte(ref)) {
				t.Fatal("resolved secret reached the MCP document")
			}
		}
	}
}

func TestMCPStoredShortSecretReflection(t *testing.T) {
	store := isolatedMCPStore(t)
	for _, value := range []string{"x", "ab", "a!", "123"} {
		if err := store.Set("fixture", value); err != nil {
			t.Fatal(err)
		}
		var sensitive credentials
		cfg := Config{Env: map[string]string{"CUSTOM": "{secret:fixture}"}}
		if _, err := resolvedEnv(cfg, &sensitive, config.Execution{}); err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"/" + value + ".", "<" + value + ">", "—" + value + "！", "foo" + value + "bar;" + value + "?"} {
			if sensitive.check(envelope{Result: []byte(`{"text":"` + text + `"}`)}) == nil || sensitive.check(envelope{Error: &rpcError{Message: text}}) == nil {
				t.Fatal("punctuation hid a reflected short credential")
			}
		}
	}
}

func TestMCPQuarantinedProjectStillShadowsGlobal(t *testing.T) {
	store := isolatedMCPStore(t)
	ws := t.TempDir()
	global := filepath.Join(filepath.Dir(store.Path()), "mcp.json")
	project := filepath.Join(ws, "mcp.yaml")
	server := helperConfig("same", "global-helper")
	server.Env = map[string]string{"LCX_MCP_HELPER": "1"}
	writeConfigFile(t, global, server)
	const bad = "servers:\n  same:\n    command: local-helper\n    env: {API_KEY: private-marker}\n"
	writeMCPFixture(t, project, bad)
	r, err := NewLayeredRegistry(ws, global, project)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	trust := trustedProject(r, false)
	if status, err := r.Start(t.Context(), "same", ws); err != nil || !status.Running || status.Scope != ScopeGlobal {
		t.Fatalf("untrusted project displaced a valid global server: %v", err)
	}
	trust.Store(true)
	if states, err := r.States(ws); err != nil || len(states) != 1 || states[0].Scope != ScopeProject || states[0].Running || states[0].Tools != 0 || states[0].LastError == "" {
		t.Fatal("quarantined project server inherited the global client or catalog")
	}
	if _, err := r.Start(t.Context(), "same", ws); !errors.Is(err, ErrServerDisabled) || r.permitsClient(ws, "same", AgentToolName("same", "echo")) {
		t.Fatal("invalid override resurrected a global or client server")
	}
	if err := r.Upsert(Config{ID: "other", Command: "helper"}); err == nil || strings.Contains(err.Error(), "private-marker") {
		t.Fatal("quarantined image was reused for a scope write")
	}
	if got, err := os.ReadFile(project); err != nil || string(got) != bad {
		t.Fatal("invalid record was silently dropped or normalized on disk")
	}
	trust.Store(false)
	if got := r.Configs(); len(got) != 1 || got[0].Scope != ScopeGlobal || got[0].Name != "global-helper" {
		t.Fatal("an untrusted project displaced a valid global server")
	}
}

func TestMCPStartupRefusesAmbiguousDocument(t *testing.T) {
	isolatedMCPStore(t)
	global := filepath.Join(t.TempDir(), "mcp.json")
	for _, raw := range []string{
		`{"servers":{"a":{"command":"helper"},"a":{"disabled":true}}}`,
		`{"servers":{},"servers":{"a":{"command":"helper"}}}`,
		`{"servers":{},"unknown":"private-marker"}`,
		`{"servers":{}} {}`,
		`{"servers":{"a":{"command":"helper"}`,
	} {
		writeMCPFixture(t, global, raw)
		if reg, err := NewLayeredRegistry(t.TempDir(), global, ""); err == nil {
			reg.Close()
			t.Fatal("startup accepted ambiguous MCP layer")
		} else if strings.Contains(err.Error(), "private-marker") {
			t.Fatal("MCP diagnostic exposed a document value")
		}
	}
}

func TestMCPFileStrictValidationAndRedaction(t *testing.T) {
	isolatedMCPStore(t)
	for _, ext := range []string{".yaml", ".json"} {
		path := filepath.Join(t.TempDir(), "mcp"+ext)
		legacy := []byte(`{"servers":{"local":{"command":"helper","include":null,"env":{"KEY":"option"},"headers":{"Authorization":"unused"}}}}`)
		if got, err := ParseConfigDocument(path, legacy); err != nil || got["local"].Env["KEY"] != "option" {
			t.Fatalf("ordinary stdio settings are not HTTP credentials: %v", err)
		}
		refs := []byte(`{"servers":{"web":{"type":"http","url":"https://example.test/?passphrase={env:KEY}","headers":{"X-Passphrase":"{secret:web.key}"}}}}`)
		if _, err := ParseConfigDocument(path, refs); err != nil {
			t.Fatalf("valid passphrase references rejected: %v", err)
		}
		for _, record := range []string{
			`{"command":"helper","futureConstraint":"private-marker"}`,
			`{"command":"helper","Disabled":true}`,
			`{"command":"helper","id":"another"}`,
			`{"command":"helper","id":""}`,
			`{"command":"helper","args":[null]}`,
			`{"command":"helper","tools":{"x":{"permission":"read","oops":1}}}`,
			`{"command":"helper","env":{"MODE":"one","MODE":"two"}}`,
			`{"command":"helper","env":{"API_KEY":"private-marker"}}`,
			`{"command":"helper","env":{"SSH_PASSPHRASE":"private-marker"}}`,
			`{"command":"helper","env":{"MODE":"{env:bad name}"}}`,
			`{"command":"helper","env":{"MODE":"{secret:bad name}"}}`,
			`{"command":"helper","env":{"TOKEN":"foo{secret:abc}"}}`,
			`{"type":"http","url":"https://example.test/?token=private-marker"}`,
			`{"type":"http","url":"https://example.test/?accessToken=private-marker"}`,
			`{"type":"http","url":"https://example.test/?passphrase=private-marker"}`,
			`{"type":"http","url":"https://example.test/?clientPassphrase=private-marker"}`,
			`{"type":"http","url":"https://example.test/","headers":{"X-Passphrase":"private-marker"}}`,
			`{"type":"http","url":"https://example.test/","headers":{"X-ClientPassphrase":"private-marker"}}`,
			`{"type":"http","url":"https://example.test/?api_key=private-marker"}`,
			`{"type":"http","url":"https://example.test/","headers":{"X-ApiKey":"private-marker"}}`,
			`{"type":"http","url":"https://example.test/","headers":{"Authorization":"Bearer private-marker"}}`,
			`{"type":"http","url":"https://example.test/","headers":{"Authorization":"Bearer {secret:bad name}"}}`,
		} {
			data := []byte(`{"servers":{"example":` + record + `}}`)
			if _, err := ParseConfigDocument(path, data); err == nil || strings.Contains(err.Error(), "private-marker") {
				t.Fatalf("accepted or disclosed invalid %s record: %s", ext, record)
			}
		}
		bad := Config{Command: "helper", Env: map[string]string{"API_KEY": "private-marker"}}
		if _, err := SaveConfigCAS(path, map[string]Config{"bad": bad}, ""); !errors.Is(err, ErrSaveUnpublished) || strings.Contains(err.Error(), "private-marker") {
			t.Fatalf("unsafe credential write: %v", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("credential rejection published data")
		}
	}
}

func TestYAMLProjectCannotEditGlobalByAlias(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires pinned project documents")
	}
	store := isolatedMCPStore(t)
	global := filepath.Join(filepath.Dir(store.Path()), "mcp.yaml")
	const original = "servers: {}\n"
	writeMCPFixture(t, global, original)
	ws := t.TempDir()
	if err := os.Symlink(global, filepath.Join(ws, "mcp.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectConfigPath(ws); err == nil {
		t.Fatal("project discovery followed an aliased leaf")
	}
	for _, path := range []string{global, filepath.Join(ws, "mcp.yaml")} {
		if _, err := SaveProjectConfigCAS(path, map[string]Config{"bad": {Command: "helper"}}, configDigest([]byte(original))); !errors.Is(err, ErrSaveUnpublished) {
			t.Fatalf("project write was not rejected: %v", err)
		}
	}
	if raw, err := os.ReadFile(global); err != nil || string(raw) != original {
		t.Fatal("project write changed the global document")
	}
}

func TestYAMLEnrolledScopePersistsActualFileDigest(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires catalog leases")
	}
	isolatedMCPStore(t)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(ws, "state"))
	path := filepath.Join(ws, "mcp.yaml")
	const original = "# local\nservers: {}\n"
	writeMCPFixture(t, path, original)
	meta, key, err := safefs.CatalogDocumentAddress(path, "scope")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	fs, err := safefs.Open(meta)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	image, err := scopeDocImage(path)
	if err != nil {
		t.Fatal(err)
	}
	table, err := newScopeV2(1, key, image)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := fs.TryCatalogLease("scope.lock", true, false)
	if err != nil {
		t.Fatal(err)
	}
	err = (lockedScope{lease, table}).persist()
	lease.Close()
	if err != nil {
		t.Fatal(err)
	}
	updated, err := SaveProjectConfigCAS(path, map[string]Config{"tool": {Command: "helper"}}, configDigest([]byte(original)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte("# local")) || configDigest(raw) != updated {
		t.Fatal("published bytes and CAS digest disagree")
	}
	source := scopeProofSource{fs: fs, key: key, kind: 1, doc: path}
	guard, err := source.readFor(false)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.lock.Close()
	if _, ok := guard.t.row("tool"); !ok {
		t.Fatal("published YAML was not enrolled with its new server binding")
	}
}
