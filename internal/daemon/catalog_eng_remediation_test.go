//go:build !windows

package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestEngRem06AliasPostCommitAttribution(t *testing.T) {
	e := p2flEnv(t)
	owner, tok := e.register(t, "owner", nil)
	ns := e.handshake(t, tok)
	e.mustOpen(t, tok, ns, "open-eng06")

	realXDG := filepath.Join(e.base, "real-xdg")
	linkXDG := filepath.Join(e.base, "link-xdg")
	realGD := filepath.Join(realXDG, "lumencortex")
	if err := os.MkdirAll(realGD, 0o700); err != nil {
		t.Fatal(err)
	}
	// Preserve existing lumencortex.json in the new XDG directory.
	oldGlobal, err := os.ReadFile(filepath.Join(e.base, "home", "xdg", "lumencortex", config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realGD, config.FileName), oldGlobal, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realGD, config.MCPFileName), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realXDG, linkXDG); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", linkXDG)

	linkMCPPath := filepath.Join(linkXDG, "lumencortex", config.MCPFileName)
	realMCPPath, err := filepath.EvalSymlinks(filepath.Join(realGD, config.MCPFileName))
	if err != nil {
		t.Fatal(err)
	}
	if realMCPPath == linkMCPPath {
		t.Fatalf("symlink fixture collapsed unexpectedly: %q == %q", linkMCPPath, realMCPPath)
	}

	// Prove real SaveConfigCAS resolves Evidence.Document to realMCPPath when an enrolled scope write
	// returns a PublicationError, NOT linkMCPPath.
	probeDir := filepath.Join(e.base, "probe-scope")
	probeReal := filepath.Join(probeDir, "real")
	probeLink := filepath.Join(probeDir, "link")
	if err := os.MkdirAll(probeReal, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(probeReal, probeLink); err != nil {
		t.Fatal(err)
	}
	probeLinkDoc := filepath.Join(probeLink, "mcp.json")
	probeRealDoc, err := filepath.EvalSymlinks(filepath.Join(probeReal, "mcp.json"))
	if err != nil {
		// File doesn't exist yet, resolve parent.
		p, err2 := filepath.EvalSymlinks(probeReal)
		if err2 != nil {
			t.Fatal(err2)
		}
		probeRealDoc = filepath.Join(p, "mcp.json")
	}
	p, err := safefs.PublishDocument(safefs.NewPublication(probeRealDoc, "", "x"), []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Document != probeRealDoc || probeRealDoc == probeLinkDoc {
		t.Fatalf("expected canonical document provenance: got=%q real=%q link=%q", p.Document, probeRealDoc, probeLinkDoc)
	}

	// Now inject real SaveConfigCAS followed by canonical Evidence.Document PostcommitFinalizeUnknown,
	// matching real scopeWriteTarget/writeEnrolledScope behavior under XDG symlink parent.
	var passedPath string
	e.d.coordMu.Lock()
	e.d.testMCPSave = func(path string, servers map[string]mcp.Config, expected string) (string, error) {
		passedPath = path
		digest, cerr := mcp.SaveConfigCAS(path, servers, expected)
		if cerr != nil {
			return "", cerr
		}
		return "", &safefs.PublicationError{
			Evidence: safefs.Publication{
				Document:    realMCPPath,
				Expected:    expected,
				Target:      digest,
				Transaction: "canonical-enrolled-txn",
				Outcome:     safefs.PostcommitFinalizeUnknown,
				Stage:       "authority-finalization",
			},
			Cause: errors.New("scope.v2 finalize sync failed"),
		}
	}
	e.d.coordMu.Unlock()

	_, expectedDigest, err := mcp.ReadConfigDocument(linkMCPPath)
	if err != nil {
		t.Fatal(err)
	}
	_, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: expectedDigest,
		Servers:        json.RawMessage("{}"),
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "eng06-symlink-finalize"})

	rec := p2flGlobal(t, e.d, ns, "eng06-symlink-finalize", owner)
	obs := p2flObligations(t, e.d)
	if passedPath != linkMCPPath {
		t.Fatalf("daemon resolved unexpected path %q want %q", passedPath, linkMCPPath)
	}
	if he == nil || he.Code != hostapi.CodeOutcomeUnknown || rec.Disposition == session.HostDispositionCleanupPending || len(obs) != 0 {
		t.Fatalf("known commit must join real releases, not fabricate debt: rec=%v obs=%v he=%v", rec, obs, he)
	}
}
