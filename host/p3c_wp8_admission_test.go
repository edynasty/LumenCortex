package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

func wp8AdmissionTestFixture(t *testing.T) *linearFixture {
	t.Helper()
	f := newLinearFixture(t)
	cfg := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName)
	if err := os.WriteFile(cfg, mustJSON(t, map[string]any{"trustedWorkspaces": []string{f.h.facade.WorkspacePath()}}), 0600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWP8EmbeddedExplicitGrantsAndVersion(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx := context.Background()
	request := mustJSON(t, hostapi.HandshakeRequest{HostAPI: "1.5", ClientName: "WP8 fixture"})
	raw, err := f.h.Call(ctx, hostapi.MethodHandshake, request)
	if err != nil {
		t.Fatal(err)
	}
	var hs hostapi.HandshakeResponse
	if err := json.Unmarshal(raw, &hs); err != nil || hs.HostAPI != "1.5" {
		t.Fatalf("handshake: %s: %v", raw, err)
	}
	grants := map[string]hostapi.CapabilityStatus{}
	for _, c := range hs.Capabilities {
		grants[c.Name] = c
	}
	// WP8 adds the final seventeen rows of the append-only v1.5 catalog.
	catalog := hostapi.Catalog()
	if len(catalog) != 115 {
		t.Fatalf("wrong catalog size: %d", len(catalog))
	}
	for _, m := range catalog[85:102] {
		c, ok := grants[m.Capability]
		if !ok || !c.Supported || c.Permitted {
			t.Errorf("%s: wrong implicit Embedded grant: %+v", m.Name, c)
		}
	}
	scope := mustJSON(t, struct {
		Scope hostapi.Scope `json:"scope"`
	}{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}})
	const method = "workspace.storageHealth"
	if out, err := f.h.Call(ctx, method, scope); out != nil || hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("implicit grant: out=%s err=%v", out, err)
	}
	f.h.SetGrants([]string{"workspace.storage.health.v1", hostapi.CapWorkspace})
	if out, err := f.h.Call(ctx, method, scope); err != nil || len(out) == 0 {
		t.Fatalf("explicit grant: out=%s err=%v", out, err)
	}
}

// Drive the real preparation, handler and encoded-response delivery gate on the same
// call environment, pausing after the response is ready. This is a deterministic
// publication-boundary unit regression, not a claim about UDS connection-sever timing.
func TestWP8PublicationRejectsRevokedBaseGrant(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const method = "workspace.storageHealth"
	const primary = "workspace.storage.health.v1"
	m, ok := hostapi.LookupMethod(method)
	if !ok || m.Capability != primary {
		t.Fatal("WP8 storage query is not in the catalog")
	}
	gate := NewGrantGate([]string{primary, hostapi.CapWorkspace}, nil)
	gen, err := gate.Capture(primary)
	if err != nil {
		t.Fatal(err)
	}
	cc := &CallContext{ClientID: "wp8-fixture", Principal: Principal{Name: "wp8-fixture"}, Gate: gate, TransportKind: hostapi.TransportEmbedded, HostAPIMinor: 5, StrictGrantErrors: true}
	env := &callEnv{WorkspaceFacade: f.h.facade, cc: cc}
	raw := mustJSON(t, struct {
		Scope hostapi.Scope `json:"scope"`
	}{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}})
	ctx, err = PreflightWP8Read(ctx, 5, gate, method, raw, nil, hostapi.TransportEmbedded)
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if err := env.admitP3(ctx, m, raw, gen, nil); err != nil {
		t.Fatalf("admit: %v", err)
	}
	response, err := handlers[m.Name](ctx, env, raw)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	out, err := env.encodeChecked(m.Name, response)
	if err != nil || len(out) == 0 {
		t.Fatalf("response encoding: %s: %v", out, err)
	}
	revoked := make(chan struct{})
	go func() { gate.SetGrants([]string{primary}); close(revoked) }()
	select {
	case <-revoked:
	case <-ctx.Done():
		t.Fatal("replacing the grant blocked after the read completed")
	}
	written := false
	err = env.deliverGuardedResponse(ctx, gate, primary, gen, env.p3.required, out, nil, env.p3GuardedWrite(ctx, func(json.RawMessage, *hostapi.CommandReceipt) error {
		written = true
		return nil
	}))
	if written || hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("publication after base-grant removal: write=%t err=%v", written, err)
	}
}
