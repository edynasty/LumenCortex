package config

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestDuplicateHTTPAffinityHeaderCannotSelectRandomly(t *testing.T) {
	if _, err := Parse([]byte(`{"providers":{"p":{"settings":{"headers":{"X-session-id":"first","X-Session-ID":"second"}}}}}`)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("accepted ambiguous header: %v", err)
	}
}

func TestCachePolicyPublicationChecksActualProtocol(t *testing.T) {
	_, dir := env(t)
	global := filepath.Join(dir, FileName)
	ws := canon(t, t.TempDir())
	path := filepath.Join(ws, FileName)
	p := Provider{Settings: &ProviderSettings{PromptCache: "1h"}, Models: map[string]Model{"m": {}}}
	doc := File{TrustedWorkspaces: []string{ws}, Providers: map[string]Provider{"p": p}}
	if _, err := Save(global, doc, ""); !errors.Is(err, ErrInvalidConfig) || !errors.Is(err, ErrSaveUnpublished) {
		t.Fatalf("implicit Chat accepted Anthropic cache: %v", err)
	}
	p.Package = PackageAnthropicMessages
	doc.Providers["p"] = p
	if _, err := Save(global, doc, ""); err != nil {
		t.Fatal(err)
	}
	revision, err := SaveWorkspace(path, File{}, "")
	if err != nil {
		t.Fatal(err)
	}
	patch := File{Providers: map[string]Provider{"p": {Package: PackageOpenAIResponses}}}
	if _, err := SaveWorkspace(path, patch, revision); !errors.Is(err, ErrInvalidConfig) || !errors.Is(err, ErrSaveUnpublished) {
		t.Fatalf("published an unreadable merged catalog: %v", err)
	}
	if got, err := ReadDocument(path); err != nil || got.Digest != revision {
		t.Fatal("rejection replaced the original workspace file")
	}
	patch.Providers["p"] = Provider{Package: PackageOpenAIResponses, Settings: &ProviderSettings{PromptCache: "off"}}
	if _, err := SaveWorkspace(path, patch, revision); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	m, err := cfg.Resolve("p/m")
	if err != nil || m.PromptCache != "off" || m.Package != PackageOpenAIResponses {
		t.Fatalf("saved override does not round trip: %v", err)
	}
}
