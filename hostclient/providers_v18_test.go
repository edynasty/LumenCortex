package hostclient

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestV18ProviderProbesNeedANegotiatedDaemon(t *testing.T) {
	ctx := context.Background()
	tr := &p3cSDKTransport{result: json.RawMessage(`{"ok":true,"modelCount":2,"models":["a","b"]}`)}
	for name, tc := range map[string]struct {
		client *Client
		code   hostapi.Code
	}{
		"1.7 daemon": {p3cSDKClient(tr, "1.7", hostapi.TransportDaemon, hostapi.CapProvidersProbe), hostapi.CodeNotSupported},
		"embedded":   {p3cSDKClient(tr, "1.8", hostapi.TransportEmbedded, hostapi.CapProvidersProbe), hostapi.CodeNotSupported},
		"unlisted":   {p3cSDKClient(tr, "1.8", hostapi.TransportDaemon), hostapi.CodeNotSupported},
	} {
		if _, err := tc.client.ProvidersTestConnection(ctx, hostapi.ProvidersTestConnectionRequest{ProviderID: "p"}); hostapi.CodeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := tc.client.ProvidersDiscoverModels(ctx, hostapi.ProvidersDiscoverModelsRequest{ProviderID: "p"}); hostapi.CodeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(tr.calls) != 0 {
		t.Fatalf("a refused probe was sent: %v", tr.calls)
	}
	c := p3cSDKClient(tr, "1.8", hostapi.TransportDaemon, hostapi.CapProvidersProbe)
	if v, err := c.ProvidersTestConnection(ctx, hostapi.ProvidersTestConnectionRequest{ProviderID: "p"}); err != nil || !v.OK || v.ModelCount != 2 {
		t.Fatalf("test: %+v %v", v, err)
	}
	if v, err := c.ProvidersDiscoverModels(ctx, hostapi.ProvidersDiscoverModelsRequest{ProviderID: "p"}); err != nil || len(v.Models) != 2 {
		t.Fatalf("discover: %+v %v", v, err)
	}
}
