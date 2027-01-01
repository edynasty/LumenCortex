package hostclient

import (
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestRosterSDKGrants(t *testing.T) {
	for _, m := range hostapi.Catalog() {
		if !hostapi.IsRosterMethod(m.Name) {
			continue
		}
		caps := hostapi.DispatchRequired(m.Name)
		if !slices.Contains(caps, m.Capability) {
			caps = append(caps, m.Capability)
		}
		check := func(v string, grants []string) error {
			return p3cSDKClient(&p3cSDKTransport{}, v, hostapi.TransportDaemon, grants...).requireBot(m.Name)
		}
		if err := check("1.25", caps); err != nil || check("1.24", caps) == nil {
			t.Fatal(m.Name, err)
		}
		for i, g := range caps {
			if check("1.25", slices.Concat(caps[:i], caps[i+1:])) == nil {
				t.Fatal(m.Name, g)
			}
		}
	}
}
