//go:build darwin || linux

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func TestP4WP2ContractGrantReload(t *testing.T) {
	t.Setenv("LCX_COGNITION", "0")
	e := p2oNewEnv(t, nil)
	caps := []string{hostapi.CapDebugDAP, hostapi.CapPluginsManage, hostapi.CapPluginsDeclarative, hostapi.CapDebugDAPControl, hostapi.CapDebugDAPEvaluate, hostapi.CapDebugDAPAdmin, hostapi.CapAgentDebugRead, hostapi.CapAgentDebugControl, hostapi.CapAgentDebugStart, hostapi.CapMCPLiveRead, hostapi.CapMCPLiveManage, hostapi.CapSessionImportRead, hostapi.CapSessionImportWrite}
	base := []string{hostapi.CapHandshake, hostapi.CapDaemonDetach}
	id, _ := e.register(t, "wp2-reload", base)
	live := e.d.Clients().Gate(id)
	writer, err := OpenClientStore(e.daemonState, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, cap := range caps {
		before := live.Generation()
		if _, err = writer.SetGrants(id, append(slices.Clone(base), cap)); err != nil {
			t.Fatal(err)
		}
		if err = e.d.Clients().SyncFromDisk(); err != nil {
			t.Fatal(err)
		}
		reopened, err := OpenClientStore(e.daemonState, nil)
		if err != nil {
			t.Fatal(err)
		}
		if live.Generation() <= before {
			t.Fatalf("generation did not advance for %s", cap)
		}
		for _, other := range caps {
			if live.Permitted(other) != (other == cap) || reopened.Gate(id).Permitted(other) != (other == cap) {
				t.Fatalf("explicit %s leaked or lost %s", cap, other)
			}
		}
	}
	if _, err := writer.SetGrants(id, base); err != nil {
		t.Fatal(err)
	}
	if err := e.d.Clients().SyncFromDisk(); err != nil {
		t.Fatal(err)
	}
	for _, cap := range caps {
		if live.Permitted(cap) {
			t.Errorf("revoked %s survived", cap)
		}
	}
	for minor := 0; minor < 6; minor++ {
		states := daemonHandshakeCapabilities(host.NewGrantGate(allIPCGrants(), nil), minor)
		legacy := []string{"HP-P4: DAP lifecycle", "HP-P4: plugin lifecycle", "HP-P4: declarative plugin contributions"}
		for i, name := range caps {
			n := 0
			for _, s := range states {
				if s.Name != name {
					continue
				}
				n++
				if i >= 3 || s.Supported || s.Permitted || s.Available || s.Reason != legacy[i] {
					t.Errorf("1.%d leaked %s: %+v", minor, name, s)
				}
			}
			if i < 3 && n != 1 {
				t.Errorf("1.%d placeholder %s count %d", minor, name, n)
			}
		}
	}
}

func TestP4WP2ProgramDAPDiscovery(t *testing.T) {
	t.Setenv("LCX_DEBUG_CONFIG", "")
	e := p2oNewEnv(t, nil)
	id, tok := e.register(t, "wp2-discovery", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dial := func() *hostclient.Client {
		tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: e.d.Endpoint().SocketPath, Token: tok})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tr.Close() })
		c, err := hostclient.Dial(ctx, tr, "discovery", "test")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := dial()
	ns := c.Handshake().CommandNamespace
	cmd := func(id string) hostapi.IPCCommandMeta {
		return hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
	}
	v, err := c.DebugDAPHost(ctx, hostapi.DebugDAPHostRequest{})
	if err != nil || v.Environment || v.DiscoverPreference || v.DiscoveryFailed || v.Adapters == nil || len(e.d.workspaces.Engines()) != 0 {
		t.Fatalf("global call opened a workspace or invented a preference: %+v %v", v, err)
	}
	opened, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, cmd("ws-a")), hostapi.WorkspaceOpenRequest{Path: e.wsDir, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	a := hostapi.DebugDAPHostRequest{Scope: &hostapi.Scope{WorkspaceID: opened.Workspace.WorkspaceID}, AttachmentID: opened.AttachmentID}
	engine := e.d.workspaces.Engines()[a.Scope.WorkspaceID]
	if engine == nil {
		t.Fatal("missing Engine")
	}
	req := hostapi.DebugDAPDiscoverySetRequest{Discover: true, ExpectedRevision: v.Revision}
	first, r, err := c.DebugDAPDiscoverySet(ctx, cmd("discover"), req)
	if err != nil || !first.EffectiveOnNextOpen || !first.Discover || !hostapi.ValidP4Digest(first.Revision) || r == nil || r.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("set failed: %+v %v", first, err)
	}
	again, rr, err := c.DebugDAPDiscoverySet(ctx, cmd("discover"), req)
	if err != nil || again != first || rr == nil || rr.CommandID != r.CommandID {
		t.Fatalf("replay: %+v %v", again, err)
	}
	req.Discover = false
	if _, _, err = c.DebugDAPDiscoverySet(ctx, cmd("discover"), req); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("intent conflict: %v", err)
	}
	if _, _, err = c.DebugDAPDiscoverySet(ctx, cmd("stale"), req); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale preference: %v", err)
	}
	rec, err := e.d.globalReceipts.Get(ctx, ns, "discover", id)
	if err != nil || rec.Method != hostapi.MethodDebugDAPDiscoverySet || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") {
		t.Fatalf("global receipt binding missing: %v", err)
	}
	observed, err := c.DebugDAPHost(ctx, a)
	if err != nil || observed.EffectiveSource != "none" || !observed.DiscoverPreference || observed.Revision != first.Revision || len(observed.Adapters) != 0 || engine != e.d.workspaces.Engines()[a.Scope.WorkspaceID] {
		t.Fatalf("existing engine changed: %+v %v", observed, err)
	}
	opts, src, failed := p4DebugOptions(e.daemonState)
	if failed || src != "preference" || opts == nil || !opts.Discover {
		t.Fatalf("preference not read for next open: %s %t", src, failed)
	}
	// Environment has priority. Register a synthetic adapter but never spawn it.
	path := filepath.Join(e.base, "host-dap.json")
	if err := os.WriteFile(path, []byte(`{"adapters":[{"id":"wp2fake","command":"/bin/echo","language":"go"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_DEBUG_CONFIG", path)
	dir := filepath.Join(e.base, "ws-b")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, cmd("ws-b")), hostapi.WorkspaceOpenRequest{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	b := hostapi.DebugDAPHostRequest{Scope: &hostapi.Scope{WorkspaceID: other.Workspace.WorkspaceID}, AttachmentID: other.AttachmentID}
	view, err := c.DebugDAPHost(ctx, b)
	if err != nil || view.EffectiveSource != "environment" || !view.Environment || !view.DiscoverPreference || view.DiscoveryFailed || len(view.Adapters) != 1 || view.Adapters[0].ID != "wp2fake" {
		t.Fatalf("effective environment: %+v %v", view, err)
	}
	b.AttachmentID = a.AttachmentID
	if _, err = c.DebugDAPHost(ctx, b); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("foreign attachment: %v", err)
	}
	for _, invalid := range []string{`{"unknown":1}`, `{} {}`, `null`, strings.Repeat("x", (1<<20)+1)} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if o, source, bad := p4DebugOptions(e.daemonState); !bad || o != nil || source != "environment" {
			t.Error("invalid environment fell back to preference")
		}
	}
	t.Setenv("LCX_DEBUG_CONFIG", "relative")
	if o, _, bad := p4DebugOptions(e.daemonState); !bad || o != nil {
		t.Fatal("relative config accepted")
	}
}
