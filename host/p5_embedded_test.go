package host_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestP5TrustedEmbedded(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{trusted: true})
	if hs := h.client.Handshake(); hs.HostAPI != hostapi.APIVersion || hs.Transport != hostapi.TransportEmbedded {
		t.Fatalf("negotiation: %+v", hs)
	}
	s := h.session("embedded owner")
	r, err := h.start(s.SessionID, "embedded-run")
	if err != nil {
		t.Fatal(err)
	}
	if got := h.settle(r); got.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("trusted run: %+v", got)
	}
	h.server.SetGrants(hostapi.SupportedCapabilities())
	denied := 0
	for _, m := range hostapi.Catalog() {
		if !hostapi.IsP4Method(m.Name) {
			continue
		}
		if m.Since == "1.6" && !hostapi.IsDaemonOnlyCapability(m.Capability) {
			t.Errorf("%s: not daemon-only", m.Name)
			continue
		}
		raw := json.RawMessage("{}")
		if m.Kind == hostapi.KindStream {
			stream, err := h.server.Stream(ctx, m.Name, raw)
			if stream != nil {
				stream.Close()
				t.Errorf("%s: unexpectedly opened", m.Name)
			}
			if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Errorf("%s: %v", m.Name, err)
			}
		} else if out, err := h.server.Call(ctx, m.Name, raw); len(out) != 0 || hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Errorf("%s: %q %v", m.Name, out, err)
		}
		denied++
	}
	if denied == 0 {
		t.Fatal("no daemon methods exercised")
	}
	t.Logf("HP-24 embedded run settled; %d daemon-only methods refused despite explicit grants", denied)
}
