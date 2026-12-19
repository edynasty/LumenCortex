package backend

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DESK-W1-SubWP2 Q1: Core's embeddedGrants(nil) leaves out every Host API 1.5 addition, so Desktop
// opens the Embedded Host with its own explicit grant set. Every 1.5 read Desktop consumes is permitted,
// the daemon-only native-child recovery commands are not, and the context-graph experience stays off
// while Cognitive is off (v0.3.0). SetGrants(nil) restores that same set, not Core's legacy one.
func TestSubWP2EmbeddedGrantsAreExplicit(t *testing.T) {
	t.Setenv("LCX_COGNITION", "")
	r, _ := openHostRuntime(t)
	permitted := func(c string) bool {
		s := r.host.client.Capability(c)
		return s.Supported && s.Available && s.Permitted
	}
	check := func(when string) {
		t.Helper()
		if r.host.apiVersion != hostapi.APIVersion {
			t.Fatalf("%s: negotiated %q, want %q", when, r.host.apiVersion, hostapi.APIVersion)
		}
		for _, c := range hostapi.SupportedCapabilities() {
			if !hostapi.IsV15AddedCapability(c) && c != hostapi.CapRecoveryChild {
				continue
			}
			want := !hostapi.IsDaemonOnlyCapability(c) && c != hostapi.CapSessionContextExperience
			if got := permitted(c); got != want {
				t.Errorf("%s: %s permitted=%v, want %v", when, c, got, want)
			}
		}
	}
	check("open")
	ctx := context.Background()
	health := func() error {
		_, err := r.host.client.WP8WorkspaceStorageHealth(ctx, hostapi.WP8WorkspaceStorageHealthRequest{Scope: r.host.client.Workspace()})
		return err
	}
	if err := health(); err != nil {
		t.Fatalf("a granted 1.5 read: %v", err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	if err := health(); hostCode(err) != hostapi.CodePermissionDenied {
		t.Fatalf("revoked 1.5 read: err=%v, want PERMISSION_DENIED", err)
	}
	r.host.embedded.SetGrants(nil)
	if err := health(); err != nil {
		t.Fatalf("the 1.5 read after SetGrants(nil): %v", err)
	}
	check("restored")
}

// With Cognitive on, the experience grant is Desktop's to give; nothing else changes.
func TestSubWP2EmbeddedGrantsCognitionOn(t *testing.T) {
	t.Setenv("LCX_COGNITION", "1")
	r, _ := openHostRuntime(t)
	if s := r.host.client.Capability(hostapi.CapSessionContextExperience); !s.Permitted {
		t.Fatalf("experience with LCX_COGNITION=1: %+v", s)
	}
	if s := r.host.client.Capability(hostapi.CapRecoveryChildRecover); s.Permitted {
		t.Fatalf("a daemon-only command is permitted in process: %+v", s)
	}
}
