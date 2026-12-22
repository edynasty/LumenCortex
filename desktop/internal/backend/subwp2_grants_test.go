package backend

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DT-08: Desktop's daemon client registers an explicit grant set (desktopDaemonGrants). Every
// supported capability that is not embedded-only is permitted on the connection, except the
// context-graph experience, which follows the Cognitive opt-in (off in v0.3.0).
func TestDaemonGrantsFollowTheCognitiveOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, reading string
		experience    bool
	}{
		{"default_off", "", false},
		{"on", "1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LCX_COGNITION", tc.reading)
			r, _ := openHostRuntime(t)
			for _, c := range hostapi.SupportedCapabilities() {
				s := r.host.client.Capability(c)
				permitted := s.Supported && s.Available && s.Permitted
				want := !hostapi.IsEmbeddedOnlyCapability(c)
				if c == hostapi.CapSessionContextExperience {
					want = tc.experience
				}
				if permitted != want {
					t.Errorf("%s permitted=%v (%+v), want %v", c, permitted, s, want)
				}
			}
		})
	}
}
