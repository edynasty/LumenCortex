//go:build darwin || linux

package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestTrustRevocationDoesNotDependOnProjectRoutes(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "editor", nil)
	ns := e.handshake(t, token)
	ws := e.mustOpen(t, token, ns, "open").Workspace.WorkspaceID
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	doc, err := config.ReadDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.ApplyWorkspaceTrust(&doc.File, e.wsDir, true); err != nil {
		t.Fatal(err)
	}
	doc.File.Roles = map[string]config.RoleChain{"default": {"project/only"}}
	digest, err := config.Save(path, doc.File, doc.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.wsDir, config.FileName), []byte(`{"providers":{"project":{"models":{"only":{}}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(e.wsDir); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(""); err == nil {
		t.Fatal("fixture requires a project-only provider")
	}
	revoke := func(id, expected string) *hostapi.Error {
		t.Helper()
		_, he, _ := callDaemonRPC[hostapi.ConfigTrustSetResult](t, e.cli, token, hostapi.MethodConfigTrustSet,
			hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: ws}, ExpectedGlobalDigest: expected, Trusted: false},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
		return he
	}
	if he := revoke("stale", doc.Digest); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale trust update: %v", he)
	}
	if he := revoke("revoke", digest); he != nil {
		t.Fatal(he)
	}
	after, err := config.ReadDocument(path)
	if err != nil || after.Digest == digest || len(after.File.TrustedWorkspaces) != 0 || len(after.File.Roles["default"]) != 1 {
		t.Fatalf("revocation was not a trust-only write: %v", err)
	}
	if _, err := config.Load(e.wsDir); err == nil {
		t.Fatal("revoked provider is still trusted")
	}
}

func TestEngRem02MembershipRefusalIsDurableAndDistinct(t *testing.T) {
	e := p2oNewEnv(t, nil)
	base, err := filepath.EvalSymlinks(e.base)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "home", "xdg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "home", "xdg-state"))
	owner, tok := e.register(t, "fixture owner", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	gd, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(gd, config.FileName)
	before, err := config.ReadDocument(doc)
	if err != nil {
		t.Fatal(err)
	}
	untracked := filepath.Join(base, "untracked")
	if err = os.Mkdir(untracked, 0o700); err != nil {
		t.Fatal(err)
	}
	before.File.TrustedWorkspaces = []string{untracked}
	dig, err := config.Save(doc, before.File, before.Digest)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(doc)
	if err != nil {
		t.Fatal(err)
	}
	initializeUntrackedMembershipFixture(t, doc, untracked, raw)
	if err = os.Remove(untracked); err != nil {
		t.Fatal(err)
	}

	request := hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: ws}, Trusted: true, ExpectedGlobalDigest: dig}
	call := func(cid string, req hostapi.ConfigTrustSetRequest) *hostapi.Error {
		t.Helper()
		_, he, _ := callDaemonRPC[hostapi.ConfigTrustSetResult](t, e.cli, tok, hostapi.MethodConfigTrustSet, req,
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cid})
		return he
	}
	checkRefusal := func(he *hostapi.Error) {
		t.Helper()
		var details struct{ Reason string }
		if he == nil || he.Code != hostapi.CodePreconditionFailed || json.Unmarshal(he.Details, &details) != nil || details.Reason != "GTA_OPAQUE_MEMBERSHIP_RECOVERY_LIMITATION" {
			t.Fatalf("want a distinct membership refusal, got %+v", he)
		}
	}
	checkRefusal(call("membership", request))
	rec := p2flGlobal(t, e.d, ns, "membership", owner)
	if rec.Phase != session.HostReceiptRejected {
		t.Fatalf("unpublished document saved a non-rejection receipt: %+v", rec)
	}
	checkRefusal(call("membership", request))
	stale := request
	stale.ExpectedGlobalDigest = before.Digest
	if he := call("stale", stale); he == nil || he.Code != hostapi.CodePreconditionFailed || len(he.Details) != 0 {
		t.Fatalf("ordinary digest conflict must remain distinct: %+v", he)
	}
	after, err := os.ReadFile(doc)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatalf("refusal modified the configuration document: %v", err)
	}
}

// This isolated journal records an untracked member. There is no enrolled row
// or managed Engine; the fixture cannot grant any catalog access.
func initializeUntrackedMembershipFixture(t *testing.T, doc, workspace string, raw []byte) {
	t.Helper()
	meta, _, err := safefs.CatalogDocumentAddress(doc, "trust")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	identity := func(dir string) string {
		t.Helper()
		id, err := safefs.PhysicalCatalogDirectory(dir)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	hash := func(s string) string { return strings.TrimPrefix(config.Digest([]byte(s)), "sha256:") }
	key := hash("lc.catalog.trust-document.v2\x00" + identity(meta) + "\x00" + identity(filepath.Dir(doc)) + "\x00" + filepath.Base(doc))
	member := hash("lc.catalog.workspace.v2\x00" + key + "\x00" + identity(workspace))
	docWitness := hash("lc.catalog.config.v2\x00\x01" + string(raw))
	setWitness := hash("lc.catalog.trust-set.v2\x00\x40" + member)
	zero := fmt.Sprintf("%016x", 0)
	journal, err := safefs.SealAuthority([]any{2, key, strings.Repeat("a", 32), zero, zero, docWitness, setWitness, 0, 0, []any{}, nil, nil}, 11, safefs.CatalogTrustBytes)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := safefs.Open(meta)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	lease, err := fs.TryCatalogLease("trust.lock", true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if _, err = lease.WriteAuthority("trust.v2", journal); err != nil {
		t.Fatal(err)
	}
}
